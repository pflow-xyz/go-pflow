package cel

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

// The vector checks proper: every guard's CEL text, every initial marking and
// every firing verdict in the conformance vectors. The file's pin and the
// whole-file checks are in conformance_test.go, kept apart so that a new pin
// does not change this file, the only test source of Bazel's per-net targets.

type vectors struct {
	Version int                        `json:"version"`
	Nets    map[string]json.RawMessage `json:"nets"`
	Guards  []struct {
		Net          string  `json:"net"`
		Transition   string  `json:"transition"`
		TransitionID string  `json:"transition_id"`
		Guard        *string `json:"guard"`
		CEL          *string `json:"cel"`
		Error        string  `json:"error"`
		Access       *string `json:"access"`
		AccessCEL    *string `json:"access_cel"`
	} `json:"guards"`
	InitialMarkings []struct {
		Net     string          `json:"net"`
		Marking json.RawMessage `json:"marking"`
	} `json:"initial_markings"`
	Firings []struct {
		Name         string          `json:"name"`
		Net          string          `json:"net"`
		Transition   string          `json:"transition"`
		TransitionID string          `json:"transition_id"`
		Bindings     json.RawMessage `json:"bindings"`
		MarkingIn    json.RawMessage `json:"marking_in"`
		MarkingOut   json.RawMessage `json:"marking_out"`
		Expect       struct {
			Valid     bool   `json:"valid"`
			Violation string `json:"violation"`
			At        string `json:"at"`
			Error     string `json:"error"`
		} `json:"expect"`
	} `json:"firings"`
}

// vectorsEnv names a file to read in place of testdata/conformance.json: one
// net's slice of it, written by cel/internal/vectorsplit. Bazel's per-net
// targets (//cel:conformance_<net>, cel/conformance.bzl) set it, so each net's
// vectors are a separate test input and changing one net re-runs one target.
// Unset (go test, //cel:cel_test), the whole file is read.
const (
	vectorsEnv    = "CEL_CONFORMANCE_VECTORS"
	vectorsNetEnv = "CEL_CONFORMANCE_NET"
)

func vectorsPath() string {
	if p := os.Getenv(vectorsEnv); p != "" {
		return p
	}
	return "testdata/conformance.json"
}

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	data, err := os.ReadFile(vectorsPath())
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func (v *vectors) net(t *testing.T, name string) *Net {
	t.Helper()
	raw, ok := v.Nets[name]
	if !ok {
		t.Fatalf("no net %q", name)
	}
	var n Net
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		t.Fatalf("net %s: %v", name, err)
	}
	return &n
}

func mustMarking(t *testing.T, raw json.RawMessage) Marking {
	t.Helper()
	m, err := ParseMarking(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestConformanceSlice checks a per-net target was handed the slice it names:
// exactly one net, with at least one vector. It is a no-op on the whole file.
func TestConformanceSlice(t *testing.T) {
	want := os.Getenv(vectorsNetEnv)
	if want == "" {
		t.Skip("whole file, not a per-net slice")
	}
	v := loadVectors(t)
	if _, ok := v.Nets[want]; !ok || len(v.Nets) != 1 {
		names := make([]string, 0, len(v.Nets))
		for n := range v.Nets {
			names = append(names, n)
		}
		t.Fatalf("%s: want exactly net %q, got %v", vectorsPath(), want, names)
	}
	if len(v.Guards)+len(v.InitialMarkings)+len(v.Firings) == 0 {
		t.Fatalf("%s: net %q has no vectors", vectorsPath(), want)
	}
}

func TestConformanceGuardsByteForByte(t *testing.T) {
	v := loadVectors(t)
	if v.Version != 4 {
		t.Fatalf("conformance vectors version %d, want 4", v.Version)
	}
	for _, g := range v.Guards {
		if want := g.Net + "#transition:" + g.Transition; g.TransitionID != want {
			t.Errorf("%s %s: transition_id %q, want %q", g.Net, g.Transition, g.TransitionID, want)
		}
		s := v.net(t, g.Net).Schema
		if g.Guard != nil {
			got, ok, err := ActionGuardCEL(s, g.Transition)
			switch {
			case g.CEL != nil:
				if err != nil || !ok || got != *g.CEL {
					t.Errorf("%s %s:\n got  %q (%v)\n want %q", g.Net, g.Transition, got, err, *g.CEL)
				}
			default:
				var te *TranslateError
				if g.Error != "guard_untranslatable" || !errors.As(err, &te) {
					t.Errorf("%s %s: want %s, got %q, %v", g.Net, g.Transition, g.Error, got, err)
				}
			}
		}
		got, ok, err := ActionAccessCEL(s, g.Transition)
		switch {
		case g.AccessCEL != nil:
			if err != nil || !ok || got != *g.AccessCEL {
				t.Errorf("%s %s access:\n got  %q (%v)\n want %q", g.Net, g.Transition, got, err, *g.AccessCEL)
			}
		case ok || err != nil:
			t.Errorf("%s %s: no access expected, got %q, %v", g.Net, g.Transition, got, err)
		}
	}
}

func TestConformanceInitialMarkings(t *testing.T) {
	v := loadVectors(t)
	for _, m := range v.InitialMarkings {
		got, err := InitialMarking(v.net(t, m.Net))
		if err != nil {
			t.Fatal(err)
		}
		if want := mustMarking(t, m.Marking); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", m.Net, got, want)
		}
	}
}

func TestConformanceFirings(t *testing.T) {
	v := loadVectors(t)
	for _, x := range v.Firings {
		b, err := ParseBindings(x.Bindings)
		if err != nil {
			// A binding JSON cannot hold exactly (2.5) is the vector's point:
			// decode it loosely and let ValidateFiring refuse it.
			var loose map[string]any
			if json.Unmarshal(x.Bindings, &loose) != nil {
				t.Fatal(err)
			}
			b = Bindings(loose)
		}
		err = ValidateFiring(v.net(t, x.Net), mustMarking(t, x.MarkingIn), x.Transition, b, mustMarking(t, x.MarkingOut))
		if want := x.Net + "#transition:" + x.Transition; x.TransitionID != want {
			t.Errorf("%s: transition_id %q, want %q", x.Name, x.TransitionID, want)
		}
		var vi *Violation
		switch {
		case x.Expect.Valid && err == nil:
		case !x.Expect.Valid && errors.As(err, &vi) && string(vi.Kind) == x.Expect.Violation && vi.Place == x.Expect.At && vi.CustomError == x.Expect.Error:
		default:
			if errors.As(err, &vi) {
				t.Errorf("%s: want %+v, got %v (error %q)", x.Name, x.Expect, err, vi.CustomError)
			} else {
				t.Errorf("%s: want %+v, got %v", x.Name, x.Expect, err)
			}
		}
	}
}
