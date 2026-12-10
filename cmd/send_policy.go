package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/openchami/magellan/internal/format"
	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"
)

type sendRule struct {
	Name     string `yaml:"name"`
	Resource string `yaml:"resource"`
	Field    string `yaml:"field"`
	Pattern  string `yaml:"pattern"`
	match    *regexp.Regexp
}

func loadSendPolicy(path string) ([]sendRule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rules []sendRule
	var dec interface{ Decode(any) error }
	switch format.DataFormatFromFileExt(strings.ToLower(path), "") {
	case format.FORMAT_JSON:
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		dec = d
	case format.FORMAT_YAML:
		d := yaml.NewDecoder(bytes.NewReader(data))
		d.KnownFields(true)
		dec = d
	default:
		return nil, fmt.Errorf("unsupported policy extension %q (use .json, .yaml, or .yml)", filepath.Ext(path))
	}
	if err := dec.Decode(&rules); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF || rules == nil {
		return nil, fmt.Errorf("expected exactly one policy array")
	}
	names := make(map[string]bool)
	for i := range rules {
		r := &rules[i]
		if r.Name == "" || names[r.Name] || r.Field == "" || r.Pattern == "" {
			return nil, fmt.Errorf("rule %d requires a unique name, field, and pattern", i+1)
		}
		if r.Resource != "ComputerSystem" && r.Resource != "EthernetInterface" {
			return nil, fmt.Errorf("rule %q: unsupported resource %q", r.Name, r.Resource)
		}
		names[r.Name] = true
		r.match, err = regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.Name, err)
		}
	}
	return rules, nil
}

// applySendPolicy copies the serialized inventory before filtering so collection
// output and caller-owned data remain unchanged.
func applySendPolicy(input []map[string]any, rules []sendRule) ([]map[string]any, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var output []map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&output); err != nil {
		return nil, err
	}
	filter := func(items []any, resource string, endpoint any) []any {
		kept := items[:0]
		for _, item := range items {
			fields, _ := item.(map[string]any)
			excluded := false
			for _, rule := range rules {
				value, ok := fields[rule.Field].(string)
				if rule.Resource == resource && ok && rule.match.MatchString(value) {
					log.Info().Interface("endpoint", endpoint).Str("resource", resource).
						Str("rule", rule.Name).Str("field", rule.Field).Str("value", value).
						Msg("excluding resource from SMD export")
					excluded = true
					break
				}
			}
			if !excluded {
				kept = append(kept, item)
			}
		}
		return kept
	}
	for _, endpoint := range output {
		for _, key := range []string{"Systems", "Managers"} {
			items, ok := endpoint[key].([]any)
			if !ok {
				continue
			}
			if key == "Systems" {
				items = filter(items, "ComputerSystem", endpoint["ID"])
				endpoint[key] = items
			}
			for _, item := range items {
				resource, _ := item.(map[string]any)
				if interfaces, ok := resource["ethernet_interfaces"].([]any); ok {
					resource["ethernet_interfaces"] = filter(interfaces, "EthernetInterface", endpoint["ID"])
				}
			}
		}
	}
	return output, nil
}
