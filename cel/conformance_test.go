package cel

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// conformanceSHA256 is the sha256 of testdata/conformance.json. pflow-rs's
// crates/pflow-cel/tests/conformance.rs pins the same value: change the file
// in one repo and both tests fail until the copies, and both pins, agree
// again. The file is generated in pflow-rs
// (cargo run --release -p pflow-cel --example gen_conformance) and copied
// here. Version 2 adds pflow-rs's canonical standards (pflow/*: access
// modifiers, declared bindings, struct types, batch arcs), each guard's
// access_cel, and each vector's transition_id.
const conformanceSHA256 = "1679ab4f3287e9bc334b82c60265991f6947e81b27220f92de795bc018369e1b"

// The vector checks themselves are in conformance_vectors_test.go: this file
// holds only the pin and the whole-file checks, so a new pin does not touch
// the one test source of Bazel's per-net targets (//cel:conformance_<net>,
// declared in cel/conformance.bzl, one per net in the file).

func TestConformanceChecksum(t *testing.T) {
	data, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != conformanceSHA256 {
		t.Fatalf("conformance.json is %s, pinned %s: update the pin here and in pflow-rs", got, conformanceSHA256)
	}
}

// TestConformanceCoverage holds the whole file to a floor, so a truncated or
// regenerated-empty vector file cannot pass the per-net checks vacuously.
func TestConformanceCoverage(t *testing.T) {
	if os.Getenv(vectorsEnv) != "" {
		t.Skip("a per-net slice; the floor is for the whole file")
	}
	v := loadVectors(t)
	if v.Version != 2 {
		t.Fatalf("conformance.json version %d, want 2", v.Version)
	}
	if len(v.Guards) < 150 {
		t.Fatalf("too few guards: %d", len(v.Guards))
	}
	if len(v.Nets) < 26 {
		t.Fatalf("too few nets: %d", len(v.Nets))
	}
}
