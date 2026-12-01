package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const sample = `{
  "about": "changes here must not reach any slice",
  "version": 2,
  "nets": {"a/X": {"n": 1}, "b/Y": {"n": 2.50}},
  "guards": [{"net": "a/X", "g": 1}, {"net": "b/Y", "g": 2}, {"net": "a/X", "g": 3}],
  "initial_markings": [{"net": "b/Y", "m": {}}],
  "firings": [{"net": "a/X", "f": 1}]
}`

func TestSplit(t *testing.T) {
	got, err := Split([]byte(sample), []string{"a/X", "b/Y"})
	if err != nil {
		t.Fatal(err)
	}
	var x struct {
		Version int                        `json:"version"`
		Nets    map[string]json.RawMessage `json:"nets"`
		Guards  []map[string]any           `json:"guards"`
		Initial []map[string]any           `json:"initial_markings"`
		Firings []map[string]any           `json:"firings"`
		About   *string                    `json:"about"`
	}
	if err := json.Unmarshal(got["a/X"], &x); err != nil {
		t.Fatal(err)
	}
	if x.Version != 2 || len(x.Nets) != 1 || len(x.Guards) != 2 || len(x.Initial) != 0 || len(x.Firings) != 1 || x.About != nil {
		t.Fatalf("a/X slice: %s", got["a/X"])
	}
	if x.Guards[0]["g"] != 1.0 || x.Guards[1]["g"] != 3.0 {
		t.Fatalf("a/X guards out of order: %s", got["a/X"])
	}
	// Entry bytes are kept as written (2.50 stays 2.50, not 2.5).
	if !strings.Contains(string(got["b/Y"]), `{"n": 2.50}`) {
		t.Fatalf("b/Y net bytes changed: %s", got["b/Y"])
	}

	// A change to one net, or to "about", leaves the other slice identical.
	changed := strings.Replace(sample, `"g": 2`, `"g": 20`, 1)
	changed = strings.Replace(changed, "must not", "MUST NOT", 1)
	again, err := Split([]byte(changed), []string{"a/X", "b/Y"})
	if err != nil {
		t.Fatal(err)
	}
	if string(again["a/X"]) != string(got["a/X"]) {
		t.Fatal("a b/Y edit changed the a/X slice")
	}
	if string(again["b/Y"]) == string(got["b/Y"]) {
		t.Fatal("a b/Y edit did not change the b/Y slice")
	}
}

func TestSplitNetsMustMatch(t *testing.T) {
	if _, err := Split([]byte(sample), []string{"a/X"}); err == nil || !strings.Contains(err.Error(), "b/Y") {
		t.Fatalf("missing target: %v", err)
	}
	if _, err := Split([]byte(sample), []string{"a/X", "b/Y", "c/Z"}); err == nil || !strings.Contains(err.Error(), "c/Z") {
		t.Fatalf("extra target: %v", err)
	}
	bad := strings.Replace(sample, `{"net": "a/X", "f": 1}`, `{"net": "q/Q", "f": 1}`, 1)
	if _, err := Split([]byte(bad), []string{"a/X", "b/Y"}); err == nil {
		t.Fatal("an entry for an undeclared net was accepted")
	}
}
