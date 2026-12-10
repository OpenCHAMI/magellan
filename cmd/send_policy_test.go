package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSendExportPolicy(t *testing.T) {
	const fixture = `[{"ID":"endpoint","Systems":[{"node_id":"HGX_Baseboard_0"},{"node_id":"host","ethernet_interfaces":[{"id":"usb0"},{"id":"eth0"}]},{"node_id":"other-vendor-aux"}],"Managers":[{"ethernet_interfaces":[{"id":"USB1"},{"id":"mgmt0"}]}]}]`
	var input []map[string]any
	require.NoError(t, json.Unmarshal([]byte(fixture), &input))
	path := filepath.Join(t.TempDir(), "policy.json")
	for _, tc := range []struct{ policy, want string }{
		{`[{"name":"board","resource":"ComputerSystem","field":"node_id","pattern":"^HGX_Baseboard"},{"name":"usb","resource":"EthernetInterface","field":"id","pattern":"(?i)^usb"}]`,
			`[{"ID":"endpoint","Systems":[{"node_id":"host","ethernet_interfaces":[{"id":"eth0"}]},{"node_id":"other-vendor-aux"}],"Managers":[{"ethernet_interfaces":[{"id":"mgmt0"}]}]}]`},
		{`[{"name":"other","resource":"ComputerSystem","field":"node_id","pattern":"^other-vendor-aux$"}]`,
			`[{"ID":"endpoint","Systems":[{"node_id":"HGX_Baseboard_0"},{"node_id":"host","ethernet_interfaces":[{"id":"usb0"},{"id":"eth0"}]}],"Managers":[{"ethernet_interfaces":[{"id":"USB1"},{"id":"mgmt0"}]}]}]`},
		{`[]`, fixture},
	} {
		require.NoError(t, os.WriteFile(path, []byte(tc.policy), 0600))
		rules, err := loadSendPolicy(path)
		require.NoError(t, err)
		output, err := applySendPolicy(input, rules)
		require.NoError(t, err)
		got, err := json.Marshal(output)
		require.NoError(t, err)
		require.JSONEq(t, tc.want, string(got))
		original, err := json.Marshal(input)
		require.NoError(t, err)
		require.JSONEq(t, fixture, string(original))
	}
	expected, err := applySendPolicy(input, mustLoadTestPolicy(t, path, `[{"name":"board","resource":"ComputerSystem","field":"node_id","pattern":"^HGX_Baseboard"}]`))
	require.NoError(t, err)
	for _, ext := range []string{".yaml", ".yml", ".YaMl"} {
		yamlPath := filepath.Join(t.TempDir(), "policy"+ext)
		actual, err := applySendPolicy(input, mustLoadTestPolicy(t, yamlPath, "- name: board\n  resource: ComputerSystem\n  field: node_id\n  pattern: '^HGX_Baseboard'\n"))
		require.NoError(t, err)
		require.Equal(t, expected, actual)
		require.NoError(t, os.WriteFile(yamlPath, []byte("- typo: true\n"), 0600))
		_, err = loadSendPolicy(yamlPath)
		require.ErrorContains(t, err, "field typo not found")
	}
	require.NoError(t, os.WriteFile(path, []byte(`[{"name":"bad","resource":"ComputerSystem","field":"node_id","pattern":"["}]`), 0600))
	_, err = loadSendPolicy(path)
	require.ErrorContains(t, err, `rule "bad"`)
}

func mustLoadTestPolicy(t *testing.T, path, body string) []sendRule {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	rules, err := loadSendPolicy(path)
	require.NoError(t, err)
	return rules
}
