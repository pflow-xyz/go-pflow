package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// sections are the conformance file's per-net arrays, in the order a slice
// writes them (pflow-rs's conformance_split has the same five). A slice of a
// version 5 file has the last two empty.
var sections = []string{"guards", "initial_markings", "firings", "invariants", "traces"}

// Split returns, for each of nets, that net's slice of the conformance file
// data. nets must be exactly the nets the file declares.
//
// A slice holds the file's version, the net, the net's entries of each section
// and, for a version 6 file, the net's trace_bounds: the shared "integer" and
// "tiers" and the net's own "graphs" and "invariants_refuted". A slice is
// written as pflow-rs's conformance_split writes it, keys sorted and indented
// by two spaces, so the two splitters agree byte for byte and an edit to one
// net's traces moves that net's slice alone.
func Split(data []byte, nets []string) (map[string][]byte, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var fileNets map[string]json.RawMessage
	if err := json.Unmarshal(raw["nets"], &fileNets); err != nil {
		return nil, fmt.Errorf("nets: %w", err)
	}
	if err := sameNets(fileNets, nets); err != nil {
		return nil, err
	}

	// entries[section][net] keeps the file's order within each net.
	entries := map[string]map[string][]json.RawMessage{}
	for _, sec := range sections {
		var list []json.RawMessage
		if r, ok := raw[sec]; ok {
			if err := json.Unmarshal(r, &list); err != nil {
				return nil, fmt.Errorf("%s: %w", sec, err)
			}
		}
		entries[sec] = map[string][]json.RawMessage{}
		for i, e := range list {
			net, err := entryNet(e)
			if err != nil {
				return nil, fmt.Errorf("%s[%d]: %w", sec, i, err)
			}
			if _, ok := fileNets[net]; !ok {
				return nil, fmt.Errorf("%s[%d]: net %q is not in \"nets\"", sec, i, net)
			}
			entries[sec][net] = append(entries[sec][net], e)
		}
	}

	// trace_bounds: shared domains, and the entries of graphs and
	// invariants_refuted by net.
	var bounds map[string]json.RawMessage
	boundsOf := map[string]map[string][]json.RawMessage{"graphs": {}, "invariants_refuted": {}}
	if r, ok := raw["trace_bounds"]; ok && len(r) > 0 && r[0] == '{' {
		if err := json.Unmarshal(r, &bounds); err != nil {
			return nil, fmt.Errorf("trace_bounds: %w", err)
		}
		for key, byNet := range boundsOf {
			var list []json.RawMessage
			if b, ok := bounds[key]; ok {
				if err := json.Unmarshal(b, &list); err != nil {
					return nil, fmt.Errorf("trace_bounds.%s: %w", key, err)
				}
			}
			for i, e := range list {
				net, err := entryNet(e)
				if err != nil {
					return nil, fmt.Errorf("trace_bounds.%s[%d]: %w", key, i, err)
				}
				if _, ok := fileNets[net]; !ok {
					return nil, fmt.Errorf("trace_bounds.%s[%d]: net %q is not in \"nets\"", key, i, net)
				}
				byNet[net] = append(byNet[net], e)
			}
		}
	}

	out := make(map[string][]byte, len(nets))
	for _, net := range nets {
		slice := map[string]any{
			"version": raw["version"],
			"nets":    map[string]json.RawMessage{net: fileNets[net]},
		}
		for _, sec := range sections {
			slice[sec] = orEmpty(entries[sec][net])
		}
		if bounds != nil {
			slice["trace_bounds"] = map[string]any{
				"integer":            nullIfAbsent(bounds["integer"]),
				"tiers":              nullIfAbsent(bounds["tiers"]),
				"graphs":             orEmpty(boundsOf["graphs"][net]),
				"invariants_refuted": orEmpty(boundsOf["invariants_refuted"][net]),
			}
		}
		b, err := pretty(slice)
		if err != nil {
			return nil, fmt.Errorf("net %q: %w", net, err)
		}
		out[net] = b
	}
	return out, nil
}

func entryNet(e json.RawMessage) (string, error) {
	var head struct {
		Net string `json:"net"`
	}
	err := json.Unmarshal(e, &head)
	return head.Net, err
}

func orEmpty(l []json.RawMessage) []json.RawMessage {
	if l == nil {
		return []json.RawMessage{}
	}
	return l
}

func nullIfAbsent(r json.RawMessage) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage("null")
	}
	return r
}

// pretty writes v as serde_json's to_string_pretty does: keys sorted, two
// spaces, no HTML escaping, a final newline. Raw values keep their numbers
// and strings as they are.
func pretty(v any) ([]byte, error) {
	var compact bytes.Buffer
	enc := json.NewEncoder(&compact)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(compact.Bytes()), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func sameNets(have map[string]json.RawMessage, want []string) error {
	wanted := map[string]bool{}
	for _, n := range want {
		wanted[n] = true
	}
	var missing, extra []string
	for n := range have {
		if !wanted[n] {
			missing = append(missing, n)
		}
	}
	for n := range wanted {
		if _, ok := have[n]; !ok {
			extra = append(extra, n)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	var msg []string
	if len(missing) > 0 {
		msg = append(msg, fmt.Sprintf("nets in the file with no target (add them to CONFORMANCE_NETS in cel/conformance.bzl): %s", strings.Join(missing, ", ")))
	}
	if len(extra) > 0 {
		msg = append(msg, fmt.Sprintf("targets for nets not in the file (remove them from cel/conformance.bzl): %s", strings.Join(extra, ", ")))
	}
	if len(msg) > 0 {
		return fmt.Errorf("%s", strings.Join(msg, "; "))
	}
	return nil
}
