package magellan

import (
	"crypto/tls"
	"encoding/csv"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	urlx "github.com/openchami/magellan/internal/url"
	"github.com/openchami/magellan/pkg/client"
	"github.com/rs/zerolog/log"
)

type RemoteAsset struct {
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Protocol    string    `json:"protocol"`
	State       bool      `json:"state"`
	Timestamp   time.Time `json:"timestamp"`
	ServiceType Scanner   `json:"service_type,omitempty" db:"service_type"`
}

type Scanner string

const (
	BMC          Scanner = "bmcs"
	PDU          Scanner = "pdus"
	SchemeHTTP           = "http"
	SchemeHTTPS          = "https"
	ProtocolTCP          = "tcp"
	ProtocolTCP4         = "tcp4"
	ProtocolTCP6         = "tcp6"
)

// IsValidScanScheme reports whether the scheme is supported for scanning.
func IsValidScanScheme(scheme string) bool {
	return scheme == SchemeHTTP || scheme == SchemeHTTPS
}

// IsValidScanProtocol reports whether the network protocol is supported for scanning.
func IsValidScanProtocol(protocol string) bool {
	return protocol == ProtocolTCP || protocol == ProtocolTCP4 || protocol == ProtocolTCP6
}

// IsValidScanAssetType reports whether the asset type is supported for scanning.
func IsValidScanAssetType(assetType string) bool {
	return Scanner(assetType) == BMC || Scanner(assetType) == PDU
}

type ScanScheme string

func (value ScanScheme) String() string { return string(value) }
func (value ScanScheme) Type() string   { return "scanScheme" }
func (value *ScanScheme) Set(input string) error {
	if IsValidScanScheme(input) {
		*value = ScanScheme(input)
		return nil
	}
	return fmt.Errorf("must be http or https")
}

type ScanNetwork string

func (value ScanNetwork) String() string { return string(value) }
func (value ScanNetwork) Type() string   { return "scanNetwork" }
func (value *ScanNetwork) Set(input string) error {
	if IsValidScanProtocol(input) {
		*value = ScanNetwork(input)
		return nil
	}
	return fmt.Errorf("must be tcp, tcp4, or tcp6")
}

type ScanAssetTypes struct {
	Values  []string
	changed bool
}

func (value *ScanAssetTypes) String() string { return "[" + strings.Join(value.Values, ",") + "]" }
func (value *ScanAssetTypes) Type() string   { return "stringSlice" }
func (value *ScanAssetTypes) Set(input string) error {
	items, err := csv.NewReader(strings.NewReader(input)).Read()
	if err != nil || len(items) == 0 {
		return fmt.Errorf("must include at least one asset type: %s or %s", BMC, PDU)
	}
	for _, item := range items {
		if !IsValidScanAssetType(item) {
			return fmt.Errorf("asset types must be %s or %s", BMC, PDU)
		}
	}
	if !value.changed {
		value.Values = items
		value.changed = true
	} else {
		value.Values = append(value.Values, items...)
	}
	return nil
}

func (st Scanner) String() string {
	return string(st)
}

func (ra *RemoteAsset) String() string {
	return fmt.Sprintf("%v %s %s %s",
		ra.Timestamp,
		ra.Host,
		ra.Protocol,
		ra.ServiceType,
	)
}

// ScanParams is a collection of commom parameters passed to the CLI
type ScanParams struct {
	TargetHosts    [][]string
	Scheme         string
	Protocol       string
	Concurrency    int
	Timeout        int
	DisableProbing bool
	Insecure       bool
	Include        []string
}

// ScanForAssets() performs a net scan on a network to find available services
// running. The function expects a list of targets (as [][]string) to make requests.
// The 2D list is to permit one goroutine per BMC node when making each request.
//
// This function runs in a goroutine with the "concurrency" flag setting the
// number of concurrent requests. Only one request is made to each BMC node
// at a time, but setting a value greater than 1 with enable the requests
// to be made concurrently.
//
// If the "disableProbing" flag is set, then the function will skip the extra
// HTTP request made to check if the response was from a Redfish or JAWS service.
// Otherwise, not receiving a 200 OK response code from the HTTP request will
// remove the service from being stored in the list of scanned results.
//
// Returns a list of scanned results to be stored in cache (but isn't doing here).
func ScanForAssets(params *ScanParams) []RemoteAsset {
	if params == nil || params.Concurrency <= 0 || len(params.TargetHosts) == 0 {
		return []RemoteAsset{}
	}
	var (
		results   []RemoteAsset
		chanHosts = make(chan []string, params.Concurrency+1)
		resultsMu sync.Mutex
	)

	log.Trace().Any("hosts", params.TargetHosts).Msg("starting scan...")

	probesToRun := []struct {
		Type Scanner
		Path string
	}{}
	for _, item := range params.Include {
		if item == "bmcs" {
			probesToRun = append(probesToRun, struct {
				Type Scanner
				Path string
			}{Type: BMC, Path: "/redfish/v1/"})
		}
		if item == "pdus" {
			probesToRun = append(probesToRun, struct {
				Type Scanner
				Path string
			}{Type: PDU, Path: "/jaws/monitor/outlets"})
		}
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: params.Insecure},
	}
	probeClient := &http.Client{
		Timeout:       time.Duration(params.Timeout) * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	var wg sync.WaitGroup
	wg.Add(params.Concurrency)
	for i := 0; i < params.Concurrency; i++ {
		go func() {
			defer wg.Done()
			for {
				hosts, ok := <-chanHosts
				if !ok {
					return
				}
				for _, host := range hosts {
					foundAssets, err := rawConnect(host, params.Protocol, params.Timeout, true)
					// if we failed to connect, exit from the function
					if err != nil {
						log.Trace().Err(err).Msgf("failed to connect to host")
						continue
					}
					if !params.DisableProbing {
						assetsToAdd := []RemoteAsset{}
						for _, foundAsset := range foundAssets {
							for _, probe := range probesToRun {
								probeURL := fmt.Sprintf("%s:%d%s", foundAsset.Host, foundAsset.Port, probe.Path)
								req, err := http.NewRequest(http.MethodGet, probeURL, nil)
								if err != nil {
									log.Warn().
										Err(err).
										Str("uri", probeURL).
										Msg("could not make probing request")
									continue
								}

								res, err := probeClient.Do(req)
								if err == nil && res != nil && res.StatusCode == http.StatusOK {
									if err := res.Body.Close(); err != nil {
										log.Warn().
											Err(err).
											Str("url", probeURL).
											Msg("could not close response resource")
									}
									foundAsset.ServiceType = probe.Type
									assetsToAdd = append(assetsToAdd, foundAsset)
									log.Debug().
										Str("host", foundAsset.Host).
										Msg("adding found asset to results after probing")

									break // Found a valid service, no need to probe other types
								} else if err != nil {
									log.Error().
										Err(err).
										Str("url", probeURL).
										Msg("failed to perform request")
								}
								if res != nil {
									if err := res.Body.Close(); err != nil {
										log.Warn().
											Err(err).
											Msg("could not close response resource")
									}
								}
							}
						}
						resultsMu.Lock()
						results = append(results, assetsToAdd...)
						resultsMu.Unlock()
					} else {
						log.Debug().
							Int("count", len(foundAssets)).
							Msg("adding found assets to results without probing")
						resultsMu.Lock()
						results = append(results, foundAssets...)
						resultsMu.Unlock()
					}
				}
			}
		}()
	}

	for _, hosts := range params.TargetHosts {
		chanHosts <- hosts
	}
	close(chanHosts)
	wg.Wait()

	log.Debug().Int("asset_count", len(results)).Msg("scan complete")
	return results
}

// GenerateHostsWithSubnet() builds a list of hosts to scan using the "subnet"
// and "subnetMask" arguments passed. The function is capable of
// distinguishing between IP formats: a subnet with just an IP address (172.16.0.0)
// and a subnet with IP address and CIDR (172.16.0.0/24).
//
// NOTE: If a IP address is provided with CIDR, then the "subnetMask"
// parameter will be ignored. If neither is provided, then the default
// subnet mask will be used instead.
func GenerateHostsWithSubnet(subnet string, subnetMask *net.IPMask, additionalPorts []int, defaultScheme string) [][]string {
	if subnet == "" || subnetMask == nil {
		return nil
	}

	// convert subnets from string to net.IP to test if CIDR is included
	subnetIp := net.ParseIP(subnet)
	if subnetIp == nil {
		// not a valid IP so try again with CIDR
		ip, network, err := net.ParseCIDR(subnet)
		if err != nil {
			return nil
		}
		subnetIp = ip
		if network == nil {
			// use the default subnet mask if a valid one is not provided
			network = &net.IPNet{
				IP:   subnetIp,
				Mask: net.IPv4Mask(255, 255, 255, 0),
			}
		}
		subnetMask = &network.Mask
	}

	// generate new IPs from subnet and format to full URL
	subnetIps := generateIPsWithSubnet(&subnetIp, subnetMask)
	return urlx.FormatIPs(subnetIps, additionalPorts, defaultScheme, false)
}

// GetDefaultPorts() returns a list of default ports. The only reason to have
// this function is to add/remove ports without affecting usage.
func GetDefaultPorts() []int {
	return []int{443}
}

// rawConnect() tries to connect to the host using DialTimeout() and waits
// until a response is receive or if the timeout (in seconds) expires. This
// function expects a full URL such as https://my.bmc.host:443/ to make the
// connection.
func rawConnect(address string, protocol string, timeoutSeconds int, keepOpenOnly bool) ([]RemoteAsset, error) {
	uri, err := url.ParseRequestURI(address)
	if err != nil {
		return nil, fmt.Errorf("failed to split host/port: %w", err)
	}

	// convert port to its "proper" type
	port, err := strconv.Atoi(uri.Port())
	if err != nil {
		return nil, fmt.Errorf("failed to convert port to integer type: %w", err)
	}

	var (
		timeoutDuration = time.Second * time.Duration(timeoutSeconds)
		assets          []RemoteAsset
		asset           = RemoteAsset{
			Host:      fmt.Sprintf("%s://%s", uri.Scheme, uri.Hostname()),
			Port:      port,
			Protocol:  protocol,
			State:     false,
			Timestamp: time.Now(),
		}
	)

	// try to conntect to host (expects host in format [10.0.0.0]:443)
	target := net.JoinHostPort(uri.Hostname(), uri.Port())
	conn, err := net.DialTimeout(protocol, target, timeoutDuration)
	if err != nil {
		asset.State = false
		return nil, fmt.Errorf("failed to dial host: %w", err)
	}
	if conn != nil {
		asset.State = true
		if err = conn.Close(); err != nil {
			log.Warn().Err(err).Msg("could not close connection")
		}
	}
	if keepOpenOnly {
		if asset.State {
			assets = append(assets, asset)
		}
	} else {
		assets = append(assets, asset)
	}

	return assets, nil
}

// generateIPsWithSubnet() returns a collection of host IP strings with a
// provided subnet mask.
//
// TODO: add a way for filtering/exclude specific IPs and IP ranges.
func generateIPsWithSubnet(ip *net.IP, mask *net.IPMask) []string {
	// check if subnet IP and mask are valid
	if ip == nil || mask == nil {
		log.Error().Msg("invalid subnet IP or mask (ip == nil or mask == nil)")
		return nil
	}
	// get all IP addresses in network
	ones, bits := mask.Size()
	hosts := []string{}
	end := int(math.Pow(2, float64((bits-ones)))) - 1
	for i := 0; i < end; i++ {
		ip = client.GetNextIP(ip, 1)
		if ip == nil {
			continue
		}

		hosts = append(hosts, ip.String())
	}
	return hosts
}
