package magellan

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/openchami/magellan/pkg/test"
	"github.com/stretchr/testify/assert"
)

const (
	scheme   = "https"
	protocol = "tcp"
	timeout  = 10
)

func TestScanFlagValues(t *testing.T) {
	scanScheme := ScanScheme(SchemeHTTPS)
	assert.NoError(t, scanScheme.Set(SchemeHTTP))
	assert.Equal(t, SchemeHTTP, scanScheme.String())
	assert.Error(t, scanScheme.Set("ftp"))
	assert.Equal(t, SchemeHTTP, scanScheme.String())
	assert.Equal(t, "scanScheme", scanScheme.Type())

	scanNetwork := ScanNetwork(ProtocolTCP)
	assert.NoError(t, scanNetwork.Set(ProtocolTCP6))
	assert.Equal(t, ProtocolTCP6, scanNetwork.String())
	assert.Error(t, scanNetwork.Set("udp"))
	assert.Equal(t, ProtocolTCP6, scanNetwork.String())
	assert.Equal(t, "scanNetwork", scanNetwork.Type())

	assetTypes := ScanAssetTypes{Values: []string{string(BMC)}}
	assert.NoError(t, assetTypes.Set(string(PDU)))
	assert.Equal(t, []string{string(PDU)}, assetTypes.Values)
	assert.NoError(t, assetTypes.Set("bmcs,pdus"))
	assert.Equal(t, []string{"pdus", "bmcs", "pdus"}, assetTypes.Values)
	assert.Error(t, assetTypes.Set("bmcs,unknown"))
	assert.Error(t, assetTypes.Set(""))
	assert.Equal(t, []string{"pdus", "bmcs", "pdus"}, assetTypes.Values)
	assert.Equal(t, "[pdus,bmcs,pdus]", assetTypes.String())
	assert.Equal(t, "stringSlice", assetTypes.Type())
}

func TestScanValueValidation(t *testing.T) {
	tests := []struct {
		name     string
		validate func(string) bool
		valid    []string
		invalid  []string
	}{
		{"scheme", IsValidScanScheme, []string{SchemeHTTP, SchemeHTTPS}, []string{"", "ftp", "HTTP"}},
		{"protocol", IsValidScanProtocol, []string{ProtocolTCP, ProtocolTCP4, ProtocolTCP6}, []string{"", "udp", "TCP"}},
		{"asset type", IsValidScanAssetType, []string{string(BMC), string(PDU)}, []string{"", "bmc", "unknown"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, value := range test.valid {
				assert.True(t, test.validate(value), "%q", value)
			}
			for _, value := range test.invalid {
				assert.False(t, test.validate(value), "%q", value)
			}
		})
	}
}

type ScanTestClient struct {
	params *ScanParams
}

func NewScanTestClient() *ScanTestClient {
	return &ScanTestClient{}
}

func ServiceRoot(baseURI string) string {
	return fmt.Sprintf("%s/redfish/v1", baseURI)
}

func (c *ScanTestClient) PerformScan() []RemoteAsset {
	return ScanForAssets(c.params)
}

func TestScan(t *testing.T) {
	cases := []struct {
		name      string
		params    *ScanParams
		wantFound int
	}{
		{
			name: "no_hosts_found",
			params: &ScanParams{
				Scheme:         scheme,
				Protocol:       protocol,
				Concurrency:    1,
				Timeout:        timeout,
				DisableProbing: false,
				Insecure:       true,
				Include: []string{
					"bmcs",
				},
			},
			wantFound: 0,
		},
		{
			name: "single_host",
			params: &ScanParams{
				Scheme:         scheme,
				Protocol:       protocol,
				Concurrency:    1,
				Timeout:        timeout,
				DisableProbing: false,
				Insecure:       true,
				Include: []string{
					"bmcs",
				},
			},
			wantFound: 1,
		},
		{
			name: "multiple_hosts",
			params: &ScanParams{
				Scheme:         scheme,
				Protocol:       protocol,
				Concurrency:    1,
				Timeout:        timeout,
				DisableProbing: false,
				Insecure:       true,
				Include: []string{
					"bmcs",
				},
			},
		},
		{
			name: "subnet_scan",
			params: &ScanParams{
				Scheme:         scheme,
				Protocol:       protocol,
				Concurrency:    1,
				Timeout:        timeout,
				DisableProbing: false,
				Insecure:       true,
				Include: []string{
					"bmcs",
				},
			},
			wantFound: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			// Create a mock server
			var servers []*httptest.Server
			for range tc.wantFound {
				mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/redfish/v1/" {
						t.Fatalf("Expected to request '%s', got: %s", ServiceRoot("/"), r.URL.Path)
					}
					if r.Method != http.MethodGet {
						t.Fatalf("Expected GET request, got: %s", r.Method)
					}
					w.WriteHeader(http.StatusOK)
					_, err := w.Write([]byte(test.RESPONSE_ServiceRoot))
					assert.NoError(t, err)
				}))
				defer mockServer.Close() // Close the server when the test finishes
				servers = append(servers, mockServer)
			}

			c := NewScanTestClient()
			c.params = tc.params

			// add target hosts from mock servers created
			for _, mockServer := range servers {
				c.params.TargetHosts = append(c.params.TargetHosts, []string{mockServer.URL})
			}

			// set the number of expected responses
			tc.wantFound = len(servers)

			found := c.PerformScan()

			assert.Len(t, found, tc.wantFound)
		})
	}
}

func TestGenerateHostsFromSubnet(t *testing.T) {
	var (
		defaultSubnetMask = net.IPMask{255, 255, 255, 0}
		defaultPorts      = []int{443}
	)

	type TestCase struct {
		name           string
		subnet         string
		subnetMask     *net.IPMask
		ports          []int
		scheme         string
		wantTotalHosts int
		wantPorts      int
	}

	var getExpectedHostCount = func(tc TestCase) int {
		if net.ParseIP(tc.subnet) == nil {
			if _, _, err := net.ParseCIDR(tc.subnet); err != nil {
				return 0
			}
		}
		v, err := strconv.ParseInt(tc.subnetMask.String(), 16, 0)
		if err != nil {
			return -1
		}
		return (int(math.Pow(2, 32)) - int(v)) - 1
	}

	cases := []TestCase{
		{
			name:       "basic",
			subnet:     "172.21.0.0",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     scheme,
		},
		{
			name:       "none",
			subnet:     "10.0.0.0",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     scheme,
		},
		{
			name:       "invalid subnet",
			subnet:     "invalid",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     scheme,
		},
		{
			name:       "no subnet",
			subnet:     "",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     scheme,
		},
		{
			name:       "cidr",
			subnet:     "172.21.0.0/24",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     scheme,
		},
		{
			name:       "additional ports",
			subnet:     "172.21.0.0/24",
			subnetMask: &defaultSubnetMask,
			ports:      []int{443, 5000},
			scheme:     scheme,
		},
		{
			name:       "different scheme",
			subnet:     "172.21.0.0/24",
			subnetMask: &defaultSubnetMask,
			ports:      defaultPorts,
			scheme:     "http",
		},
	}

	for _, tc := range cases {
		tc.wantTotalHosts = getExpectedHostCount(tc)
		tc.wantPorts = len(tc.ports)
		hosts := GenerateHostsWithSubnet(
			tc.subnet,
			tc.subnetMask,
			tc.ports,
			tc.scheme,
		)

		assert.Len(t, hosts, tc.wantTotalHosts)
		for _, hostPorts := range hosts {
			assert.Len(t, hostPorts, tc.wantPorts)
		}
	}
}

func TestScanForAssetsInputAndProbeModes(t *testing.T) {
	requireEmpty := func(t *testing.T, got []RemoteAsset) {
		t.Helper()
		assert.Empty(t, got)
	}
	requireEmpty(t, ScanForAssets(nil))
	requireEmpty(t, ScanForAssets(&ScanParams{Concurrency: 1}))
	requireEmpty(t, ScanForAssets(&ScanParams{Concurrency: 0, TargetHosts: [][]string{{"http://127.0.0.1:1"}}}))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/jaws/monitor/outlets", r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	got := ScanForAssets(&ScanParams{
		TargetHosts: [][]string{{server.URL}}, Protocol: "tcp", Concurrency: 2,
		Timeout: 1, Include: []string{"pdus"},
	})
	assert.Len(t, got, 1)
	assert.Equal(t, PDU, got[0].ServiceType)

	got = ScanForAssets(&ScanParams{
		TargetHosts: [][]string{{server.URL}}, Protocol: ProtocolTCP, Concurrency: 1,
		Timeout: 1, DisableProbing: true,
	})
	assert.Len(t, got, 1)
	assert.Empty(t, got[0].ServiceType)
}

func TestRawConnect(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	assert.NoError(t, err)
	defer func() {
		assert.NoError(t, listener.Close())
	}()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			_ = conn.Close()
		}
	}()

	assets, err := rawConnect("http://"+listener.Addr().String(), "tcp", 1, true)
	assert.NoError(t, err)
	if assert.Len(t, assets, 1) {
		assert.True(t, assets[0].State)
		assert.Equal(t, "http://127.0.0.1", assets[0].Host)
	}
	_, err = rawConnect("://bad", "tcp", 1, true)
	assert.Error(t, err)
	_, err = rawConnect("http://127.0.0.1", "tcp", 1, true)
	assert.Error(t, err)
}

func TestRemoteAssetAndDefaults(t *testing.T) {
	assert.Equal(t, "bmcs", BMC.String())
	assert.Equal(t, []int{443}, GetDefaultPorts())
	asset := &RemoteAsset{Host: "https://node", Protocol: "tcp", ServiceType: BMC}
	assert.Contains(t, asset.String(), "https://node")
	assert.Nil(t, generateIPsWithSubnet(nil, nil))
}
