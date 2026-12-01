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
// access_cel, and each vector's transition_id. Version 3 adds each refusal's
// error (the custom error the standard mandates: the access modifier's, or
// the first failing guard clause's) and the standards v2.1 nets.
// Version 4 (standards v2.2): callback receivers are never the caller, a
// refusal per clause with a custom error, and each vector's not_a_call
// classes (the vocabulary is the file's not_a_call_classes); cel validates
// every vector whatever its classes.
// Version 5: for every transition with a receiver hook (a callback binding),
// refusals where the receiver's clause and another clause, or the effect,
// both fail; the error is still the first failing clause in guard order, the
// guard before the effect. A binding turned against a transition has its
// view bindings computed again (two v4 vectors move).
// Version 6 (the net is the oracle): the v5 firings, guards and initial
// markings are unchanged; the file gains traces (paths through the bounded
// reachability graph of each net, every step's verdict and marking from
// pflow-rs's firing rule), invariants (the net's P-invariants, derived from
// its arcs, asserted after every step) and trace_bounds (the domains and
// bounds the graphs were explored with; a per-net slice carries that net's share). See pflow-rs docs/conformance-v6.md.
const conformanceSHA256 = "6b276b4b42dba30fae6e6e90dd75993dd3f214cbb8acec53c393c327a7d52f8d"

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
	if v.Version != 6 {
		t.Fatalf("conformance.json version %d, want 6", v.Version)
	}
	if len(v.Guards) < 150 {
		t.Fatalf("too few guards: %d", len(v.Guards))
	}
	if len(v.Nets) < 26 {
		t.Fatalf("too few nets: %d", len(v.Nets))
	}
	if len(v.Traces) < 150 {
		t.Fatalf("too few traces: %d", len(v.Traces))
	}
	if len(v.Invariants) < 15 {
		t.Fatalf("too few invariants: %d", len(v.Invariants))
	}
	if len(v.TraceBounds) == 0 {
		t.Fatal("no trace_bounds")
	}
}
