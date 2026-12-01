package cel

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

// conformanceSHA256 is the sha256 of testdata/conformance.json. pflow-rs's
// crates/pflow-cel/tests/conformance.rs pins the same value: change the file
// in one repo and both tests fail until the copies, and both pins, agree
// again. The file is generated in pflow-rs
// (cargo run -p pflow-cel --example gen_conformance) and copied here.
const conformanceSHA256 = "408e941244762de2ce0604c8715655a5c0c04621f7b5e9a4013eab7e15ef07c6"

type vectors struct {
	Nets   map[string]json.RawMessage `json:"nets"`
	Guards []struct {
		Net        string  `json:"net"`
		Transition string  `json:"transition"`
		CEL        *string `json:"cel"`
		Error      string  `json:"error"`
	} `json:"guards"`
	InitialMarkings []struct {
		Net     string          `json:"net"`
		Marking json.RawMessage `json:"marking"`
	} `json:"initial_markings"`
	Firings []struct {
		Name       string          `json:"name"`
		Net        string          `json:"net"`
		Transition string          `json:"transition"`
		Bindings   json.RawMessage `json:"bindings"`
		MarkingIn  json.RawMessage `json:"marking_in"`
		MarkingOut json.RawMessage `json:"marking_out"`
		Expect     struct {
			Valid     bool   `json:"valid"`
			Violation string `json:"violation"`
			At        string `json:"at"`
		} `json:"expect"`
	} `json:"firings"`
}

func loadVectors(t *testing.T) ([]byte, *vectors) {
	t.Helper()
	data, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return data, &v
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

func TestConformanceChecksum(t *testing.T) {
	data, _ := loadVectors(t)
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != conformanceSHA256 {
		t.Fatalf("conformance.json is %s, pinned %s: update the pin here and in pflow-rs", got, conformanceSHA256)
	}
}

func TestConformanceGuardsByteForByte(t *testing.T) {
	_, v := loadVectors(t)
	if len(v.Guards) < 40 {
		t.Fatalf("too few guards: %d", len(v.Guards))
	}
	for _, g := range v.Guards {
		got, ok, err := ActionGuardCEL(v.net(t, g.Net).Schema, g.Transition)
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
}

func TestConformanceInitialMarkings(t *testing.T) {
	_, v := loadVectors(t)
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
	_, v := loadVectors(t)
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
		var vi *Violation
		switch {
		case x.Expect.Valid && err == nil:
		case !x.Expect.Valid && errors.As(err, &vi) && string(vi.Kind) == x.Expect.Violation && vi.Place == x.Expect.At:
		default:
			t.Errorf("%s: want %+v, got %v", x.Name, x.Expect, err)
		}
	}
}
