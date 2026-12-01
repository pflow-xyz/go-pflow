package cel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"testing"
)

// The vector checks proper: every guard's CEL text, every initial marking,
// every firing verdict, and (version 6) every trace and invariant of the
// conformance vectors. The file's pin and the whole-file checks are in
// conformance_test.go, kept apart so that a new pin does not change this
// file, the only test source of Bazel's per-net targets.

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
	// Version 6: paths through each net's bounded reachability graph, the net's
	// P-invariants and what the graphs were explored with. A slice
	// (cel/internal/vectorsplit) carries the traces and invariants of its net;
	// trace_bounds is not per net, so a slice has none.
	Traces      []trace         `json:"traces"`
	Invariants  []invariant     `json:"invariants"`
	TraceBounds json.RawMessage `json:"trace_bounds"`
}

// trace is a path from a net's genesis marking: each step is one transaction
// and the verdict the net's firing rule gives it from the marking the steps
// before it left. A valid step carries the whole marking after it; a refused
// step carries none (the marking is the one before).
type trace struct {
	Name    string          `json:"name"`
	Net     string          `json:"net"`
	Tier    string          `json:"tier"`
	Initial json.RawMessage `json:"initial"`
	Steps   []traceStep     `json:"steps"`
}

type traceStep struct {
	Transition string          `json:"transition"`
	Bindings   json.RawMessage `json:"bindings"`
	Expect     struct {
		Valid     bool   `json:"valid"`
		Violation string `json:"violation"`
		At        string `json:"at"`
		Error     string `json:"error"`
	} `json:"expect"`
	Marking  json.RawMessage `json:"marking"`
	NotACall []string        `json:"not_a_call"`
}

// invariant is a P-invariant of a net: sum(weight * total(place)) == Total
// over the terms, in every reachable marking. An "agg" of "sum" totals every
// numeric leaf of the place's value; "count" counts the leaves that are not
// the zero address (an address register such as ERC-721's owners).
type invariant struct {
	Net   string `json:"net"`
	ID    string `json:"id"`
	Terms []struct {
		Place  string `json:"place"`
		Weight int64  `json:"weight"`
		Agg    string `json:"agg"`
	} `json:"terms"`
	Total json.Number `json:"total"`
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
	if len(v.Guards)+len(v.InitialMarkings)+len(v.Firings)+len(v.Traces)+len(v.Invariants) == 0 {
		t.Fatalf("%s: net %q has no vectors", vectorsPath(), want)
	}
}

func TestConformanceGuardsByteForByte(t *testing.T) {
	v := loadVectors(t)
	if v.Version != 6 {
		t.Fatalf("conformance vectors version %d, want 6", v.Version)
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
		b := mustBindings(t, x.Bindings)
		err := ValidateFiring(v.net(t, x.Net), mustMarking(t, x.MarkingIn), x.Transition, b, mustMarking(t, x.MarkingOut))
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

// mustBindings decodes a vector's bindings. A binding JSON cannot hold exactly
// (2.5) is the vector's point: it is decoded loosely and left for the
// validator to refuse.
func mustBindings(t *testing.T, raw json.RawMessage) Bindings {
	t.Helper()
	b, err := ParseBindings(raw)
	if err != nil {
		var loose map[string]any
		if json.Unmarshal(raw, &loose) != nil {
			t.Fatal(err)
		}
		b = Bindings(loose)
	}
	return b
}

// TestConformanceTraces is version 6's replay: the Go implementation held to
// the net's own firing rule over a bounded part of each net's reachability
// graph. Each trace starts at its genesis marking and every step goes through
// the same propose/validate path the firings use, from the marking the steps
// before it left:
//
//   - a valid step must propose, from the carried marking, exactly the step's
//     marking (canonical form, as the firings compare), and ValidateFiring
//     must accept the step's marking;
//   - a refused step must come back as the same *Violation kind, at the same
//     place, with the same custom error as expect, and leave the marking it
//     was handed untouched.
//
// Steps carrying not_a_call are still run: the validator is not a contract
// call, so the classes (the zero address as the caller) bind it as well as
// anyone. After a disagreement the carried marking stays the file's, so one
// disagreement is reported once instead of as every step after it.
func TestConformanceTraces(t *testing.T) {
	v := loadVectors(t)
	var traces, steps, valid, refused, notACall int
	for _, tr := range v.Traces {
		net := v.net(t, tr.Net)
		traces++
		m := Canonical(net, mustMarking(t, tr.Initial))
		genesis, err := InitialMarking(net)
		if err != nil {
			t.Fatalf("%s: %v", tr.Name, err)
		}
		if g := Canonical(net, genesis); !reflect.DeepEqual(g, m) {
			t.Errorf("%s: initial is %v, the net's InitialMarking is %v", tr.Name, m, g)
		}
		for i, st := range tr.Steps {
			steps++
			if len(st.NotACall) > 0 {
				notACall++
			}
			where := fmt.Sprintf("%s step %d (%s)", tr.Name, i, st.Transition)
			b := mustBindings(t, st.Bindings)
			before := deepCopy(m).(Marking)
			got, err := ProposeFiring(net, m, st.Transition, b)
			if !reflect.DeepEqual(m, before) {
				t.Errorf("%s: the marking it was handed changed: was %v, now %v", where, before, m)
			}
			if st.Expect.Valid {
				valid++
				want := Canonical(net, mustMarking(t, st.Marking))
				switch {
				case err != nil:
					t.Errorf("%s: want valid, got %v (error %q)", where, err, customError(err))
				case !reflect.DeepEqual(got, want):
					t.Errorf("%s: proposed marking differs from the step's:\n got  %v\n want %v", where, got, want)
				}
				if verr := ValidateFiring(net, m, st.Transition, b, mustMarking(t, st.Marking)); verr != nil {
					t.Errorf("%s: ValidateFiring refuses the step's own marking: %v", where, verr)
				}
				m = want
				continue
			}
			refused++
			var vi *Violation
			switch {
			case err == nil:
				t.Errorf("%s: want %+v, got a valid firing", where, st.Expect)
			case !errors.As(err, &vi):
				t.Errorf("%s: want %+v, got %v", where, st.Expect, err)
			case string(vi.Kind) != st.Expect.Violation || vi.Place != st.Expect.At || vi.CustomError != st.Expect.Error:
				t.Errorf("%s: want %+v, got %v (error %q)", where, st.Expect, err, vi.CustomError)
			}
			if st.Marking != nil {
				t.Errorf("%s: a refused step carries a marking", where)
			}
		}
	}
	if len(v.Traces) > 0 && os.Getenv(vectorsEnv) == "" {
		t.Logf("replayed %d traces, %d steps (%d valid, %d refused, %d marked not_a_call)", traces, steps, valid, refused, notACall)
	}
}

func customError(err error) string {
	var vi *Violation
	if errors.As(err, &vi) {
		return vi.CustomError
	}
	return ""
}

// total is an invariant term's total over a place's value: agg "sum" adds
// every numeric leaf (nested maps down to their leaves); "count" counts the
// leaves that are not zero (not the zero address). A place the marking does
// not hold is empty: 0.
func total(agg string, value any) (*big.Int, error) {
	n := new(big.Int)
	var walk func(any) error
	walk = func(x any) error {
		switch e := x.(type) {
		case nil:
		case map[string]any:
			for _, k := range sortedKeys(e) {
				if err := walk(e[k]); err != nil {
					return err
				}
			}
		case int64:
			switch agg {
			case "sum":
				n.Add(n, big.NewInt(e))
			case "count":
				if e != 0 {
					n.Add(n, big.NewInt(1))
				}
			}
		case string:
			if agg == "count" && !isZero(e) {
				n.Add(n, big.NewInt(1))
			}
		case bool:
		default:
			return fmt.Errorf("leaf of type %T", x)
		}
		return nil
	}
	if agg != "sum" && agg != "count" {
		return nil, fmt.Errorf("unknown agg %q", agg)
	}
	if err := walk(value); err != nil {
		return nil, err
	}
	return n, nil
}

// checkInvariant reports how far sum(weight * total(place)) over inv's terms
// is from inv's total in marking m: nil when it holds.
func checkInvariant(inv *invariant, m Marking) error {
	want, ok := new(big.Int).SetString(inv.Total.String(), 10)
	if !ok {
		return fmt.Errorf("total %q is not an integer", inv.Total)
	}
	sum := new(big.Int)
	for _, term := range inv.Terms {
		n, err := total(term.Agg, m[term.Place])
		if err != nil {
			return fmt.Errorf("%s(%s): %w", term.Agg, term.Place, err)
		}
		sum.Add(sum, n.Mul(n, big.NewInt(term.Weight)))
	}
	if sum.Cmp(want) != 0 {
		return fmt.Errorf("sum of weight*total is %s, want %s", sum, want)
	}
	return nil
}

// TestConformanceInvariants asserts every invariant of the file (the net's
// P-invariants, derived from its arcs in pflow-rs) in the Go implementation's
// own genesis marking, in each trace's initial marking and after every step of
// every trace of its net. The markings are the ones the Go implementation's
// ProposeFiring carries from step to step, not the file's, so it is its firing
// rule being held to the net's conservation laws, beside TestConformanceTraces
// holding it to the net's verdicts.
func TestConformanceInvariants(t *testing.T) {
	v := loadVectors(t)
	byNet := map[string][]*invariant{}
	for i := range v.Invariants {
		inv := &v.Invariants[i]
		net := v.net(t, inv.Net)
		for _, term := range inv.Terms {
			if net.Schema.StateByID(term.Place) == nil {
				t.Errorf("%s %s: no place %q", inv.Net, inv.ID, term.Place)
			}
		}
		byNet[inv.Net] = append(byNet[inv.Net], inv)
		genesis, err := InitialMarking(net)
		if err != nil {
			t.Fatalf("%s: %v", inv.Net, err)
		}
		if err := checkInvariant(inv, Canonical(net, genesis)); err != nil {
			t.Errorf("%s %s at InitialMarking: %v", inv.Net, inv.ID, err)
		}
	}
	var asserted, markings int
	for _, tr := range v.Traces {
		invs := byNet[tr.Net]
		if len(invs) == 0 {
			continue
		}
		net := v.net(t, tr.Net)
		m := Canonical(net, mustMarking(t, tr.Initial))
		check := func(where string) {
			markings++
			for _, inv := range invs {
				asserted++
				if err := checkInvariant(inv, m); err != nil {
					t.Errorf("%s %s %s: %v", tr.Name, where, inv.ID, err)
				}
			}
		}
		check("initial")
		for i, st := range tr.Steps {
			if st.Expect.Valid {
				// The marking the Go implementation proposes, so the invariant
				// reads its firing rule and not the file's marking restated;
				// where it disagrees (TestConformanceTraces reports that) the
				// file's marking is carried on.
				got, err := ProposeFiring(net, m, st.Transition, mustBindings(t, st.Bindings))
				if err != nil {
					got = Canonical(net, mustMarking(t, st.Marking))
				}
				m = got
			}
			check(fmt.Sprintf("after step %d (%s)", i, st.Transition))
		}
	}
	if os.Getenv(vectorsEnv) == "" {
		t.Logf("%d invariants over %d nets, %d assertions over %d markings", len(v.Invariants), len(byNet), asserted, markings)
	}
}
