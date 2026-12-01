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
// version 5 file has the last two empty. trace_bounds is the file's, not a
// net's, and goes in no slice.
var sections = []string{"guards", "initial_markings", "firings", "invariants", "traces"}

// Split returns, for each of nets, that net's slice of the conformance file
// data. nets must be exactly the nets the file declares.
func Split(data []byte, nets []string) (map[string][]byte, error) {
	var file struct {
		Version json.RawMessage            `json:"version"`
		Nets    map[string]json.RawMessage `json:"nets"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if err := sameNets(file.Nets, nets); err != nil {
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
			var head struct {
				Net string `json:"net"`
			}
			if err := json.Unmarshal(e, &head); err != nil {
				return nil, fmt.Errorf("%s[%d]: %w", sec, i, err)
			}
			if _, ok := file.Nets[head.Net]; !ok {
				return nil, fmt.Errorf("%s[%d]: net %q is not in \"nets\"", sec, i, head.Net)
			}
			entries[sec][head.Net] = append(entries[sec][head.Net], e)
		}
	}

	out := make(map[string][]byte, len(nets))
	for _, net := range nets {
		var b bytes.Buffer
		b.WriteString("{\n")
		fmt.Fprintf(&b, "  \"version\": %s,\n", file.Version)
		name, _ := json.Marshal(net)
		fmt.Fprintf(&b, "  \"nets\": {%s: %s}", name, file.Nets[net])
		for _, sec := range sections {
			fmt.Fprintf(&b, ",\n  %q: [", sec)
			for i, e := range entries[sec][net] {
				if i > 0 {
					b.WriteString(",")
				}
				b.WriteString("\n    ")
				b.Write(e)
			}
			b.WriteString("\n  ]")
		}
		b.WriteString("\n}\n")
		if !json.Valid(b.Bytes()) {
			return nil, fmt.Errorf("net %q: slice is not valid JSON", net)
		}
		out[net] = b.Bytes()
	}
	return out, nil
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
