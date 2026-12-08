package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openchami/magellan/internal/cache/sqlite"
	"github.com/openchami/magellan/internal/format"
	magellan "github.com/openchami/magellan/pkg"
	"github.com/openchami/magellan/pkg/secrets"
	"github.com/openchami/magellan/pkg/test"
	"github.com/stretchr/testify/require"
)

func TestScanExampleIndentation(t *testing.T) {
	for _, line := range strings.Split(ScanCmd.Example, "\n") {
		if line != "" {
			require.True(t, strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   "), "%q", line)
		}
	}
}

func TestDiscoveryCLI(t *testing.T) {
	work := t.TempDir()
	binary := filepath.Join(work, "magellan")
	build := exec.Command("go", "build", "-o", binary, "..")
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)

	run := func(input []byte, args ...string) (string, string, int) {
		t.Helper()
		command := exec.Command(binary, args...)
		command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "XDG_CONFIG_HOME=" + work, "NO_PROXY=*"}
		command.Stdin = bytes.NewReader(input)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		if err == nil {
			return stdout.String(), stderr.String(), 0
		}
		exit, ok := err.(*exec.ExitError)
		require.True(t, ok, "%v", err)
		return stdout.String(), stderr.String(), exit.ExitCode()
	}

	bmc := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		var response string
		switch request.URL.Path {
		case "/redfish/v1/", "/redfish/v1":
			response = test.RESPONSE_ServiceRoot
		case "/redfish/v1/Chassis", "/redfish/v1/Managers":
			response = `{"Members":[],"Members@odata.count":0}`
		case "/redfish/v1/Systems":
			response = test.RESPONSE_Systems
		case "/redfish/v1/Systems/Node0":
			response = test.RESPONSE_System_Node0
		default:
			http.NotFound(writer, request)
			return
		}
		if _, err := fmt.Fprint(writer, response); err != nil {
			t.Errorf("write BMC response: %v", err)
		}
	}))
	defer bmc.Close()
	var pduUnexpected atomic.Int32
	pdu := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/jaws/monitor/outlets" {
			if _, err := fmt.Fprint(writer, `{}`); err != nil {
				t.Errorf("write PDU response: %v", err)
			}
			return
		}
		if request.URL.Path != "/redfish/v1/" {
			pduUnexpected.Add(1)
		}
		http.NotFound(writer, request)
	}))
	defer pdu.Close()

	t.Run("mixed scan and cache", func(t *testing.T) {
		cache := filepath.Join(work, "mixed.db")
		stdout, stderr, code := run(nil, "scan", bmc.URL, pdu.URL, "--include", "bmcs,pdus", "--cache", cache, "-F", "json")
		require.Zero(t, code, stderr)
		var scanned []magellan.RemoteAsset
		require.NoError(t, json.Unmarshal([]byte(stdout), &scanned))
		require.Len(t, scanned, 2)
		cached, err := sqlite.GetScannedAssets(cache)
		require.NoError(t, err)
		require.Len(t, cached, 2)
		for _, assets := range [][]magellan.RemoteAsset{scanned, cached} {
			types := []magellan.Scanner{assets[0].ServiceType, assets[1].ServiceType}
			require.ElementsMatch(t, []magellan.Scanner{magellan.BMC, magellan.PDU}, types)
		}
		for _, fromCache := range []bool{false, true} {
			args := []string{"collect", "--username", "test", "--password", "test", "--show-output", "--cache="}
			input := []byte(stdout)
			if fromCache {
				args[len(args)-1] = "--cache=" + cache
				input = nil
			}
			inventory, diagnostics, exit := run(input, args...)
			require.Zero(t, exit, diagnostics)
			var records []map[string]any
			require.NoError(t, json.Unmarshal([]byte(inventory), &records))
			require.Len(t, records, 1)
		}
		yaml, diagnostics, exit := run(nil, "scan", bmc.URL, pdu.URL, "--include", "bmcs,pdus", "--disable-cache", "-F", "yaml")
		require.Zero(t, exit, diagnostics)
		inventory, diagnostics, exit := run([]byte(yaml), "collect", "--cache=", "--username", "test", "--password", "test", "--show-output", "-f", "yaml")
		require.Zero(t, exit, diagnostics)
		var records []map[string]any
		require.NoError(t, json.Unmarshal([]byte(inventory), &records))
		require.Len(t, records, 1)
		require.Zero(t, pduUnexpected.Load())
	})

	t.Run("no responses", func(t *testing.T) {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		address := listener.Addr().String()
		require.NoError(t, listener.Close())
		outputPath := filepath.Join(work, "no-response.json")
		stdout, stderr, code := run(nil, "scan", "http://"+address, "--disable-cache", "-F", "json", "-o", outputPath)
		require.Equal(t, 1, code, stderr)
		require.Contains(t, stderr, "no responsive assets")
		require.Empty(t, stdout)
		require.NoFileExists(t, outputPath)
	})

	t.Run("invalid scan flags", func(t *testing.T) {
		for _, flag := range []string{"--scheme=ftp", "--protocol=udp", "--include=", "--include=bmcs,unknown"} {
			t.Run(flag, func(t *testing.T) {
				stdout, _, code := run(nil, "scan", bmc.URL, flag, "--disable-cache", "-F", "json")
				require.Equal(t, 1, code)
				require.Empty(t, stdout)
			})
		}
	})

	t.Run("scan environment", func(t *testing.T) {
		for _, setting := range []string{"SCAN_SCHEME=ftp", "SCAN_PROTOCOL=udp", "SCAN_INCLUDE=bmcs,unknown"} {
			command := exec.Command(binary, "scan", bmc.URL, "--disable-cache", "-F", "json")
			command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "XDG_CONFIG_HOME=" + work, "NO_PROXY=*", setting}
			stdout, err := command.Output()
			require.Error(t, err, setting)
			require.Empty(t, stdout, setting)
		}
	})

	t.Run("partial collection", func(t *testing.T) {
		broken := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			http.Error(writer, "unavailable", http.StatusServiceUnavailable)
		}))
		defer broken.Close()
		_, port, err := net.SplitHostPort(strings.TrimPrefix(bmc.URL, "http://"))
		require.NoError(t, err)
		var portNumber int
		_, err = fmt.Sscanf(port, "%d", &portNumber)
		require.NoError(t, err)
		brokenPort := broken.Listener.Addr().(*net.TCPAddr).Port
		mapping := `{"map_key":"bmc-ip-addr","id_map":{"127.0.0.1":"x0c0s0b0","localhost":"x0c0s1b0"}}`
		assets := []magellan.RemoteAsset{
			{Host: "http://127.0.0.1", Port: portNumber, State: true, ServiceType: magellan.BMC},
			{Host: "http://localhost", Port: brokenPort, State: true, ServiceType: magellan.BMC},
		}
		partial, err := magellan.CollectInventory(&assets, &magellan.CollectParams{Concurrency: 2, OutputFormat: format.FORMAT_JSON, BMCIDMap: mapping, SecretStore: secrets.NewStaticStore("test", "test")})
		require.Error(t, err)
		require.Len(t, partial, 1)
		input, err := json.Marshal(assets)
		require.NoError(t, err)
		outputPath := filepath.Join(work, "inventory.json")
		require.NoError(t, os.WriteFile(outputPath, []byte("old inventory"), 0o600))
		stdout, stderr, code := run(input, "collect", "--cache=", "--username", "test", "--password", "test", "--bmc-id-map", mapping, "--show-output", "-o", outputPath)
		require.Equal(t, 1, code, stderr)
		require.Contains(t, stderr, "failed to collect data")
		require.Empty(t, stdout)
		contents, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		require.Equal(t, "old inventory", string(contents))
		newPath := filepath.Join(work, "new-inventory.json")
		stdout, stderr, code = run(input, "collect", "--cache=", "--username", "test", "--password", "test", "--bmc-id-map", mapping, "--show-output", "-o", newPath)
		require.Equal(t, 1, code, stderr)
		require.Empty(t, stdout)
		require.NoFileExists(t, newPath)
	})

	t.Run("SMD rejection", func(t *testing.T) {
		var requests atomic.Int32
		smd := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requests.Add(1)
			http.Error(writer, "invalid inventory", http.StatusBadRequest)
		}))
		defer smd.Close()
		stdout, stderr, code := run([]byte(`[{"ID":"x0c0s0b0"}]`), "send", smd.URL)
		require.Equal(t, 1, code, stderr)
		require.Contains(t, stderr, "SMD rejected")
		require.Empty(t, stdout)
		require.EqualValues(t, 1, requests.Load())
	})
}
