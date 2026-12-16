// Package rewrite removes read arcs and inhibitor arcs from a pflow net, so
// the net can go to tools and backends that only know ordinary
// place/transition arcs, and checks that each rewrite keeps the behaviour.
//
// Arc conventions are pflow.xyz's: a read arc is a transition -> place arc
// with inhibitTransition (the transition needs m(p) >= w and leaves p as it
// is); an inhibitor arc is a place -> transition arc with inhibitTransition
// (the transition needs m(p) < w). Weights, initial markings and capacities
// are read exactly as go-pflow's reachability engine reads them.
//
// Two rewrites, applied in this order by Rewrite:
//
//   - InhibitorToComplement turns each inhibitor on a bounded place p into a
//     read of a complement place p__bar, which holds k - m(p) for p's bound k.
//   - ReadToLoop turns each read arc into a consume arc and a produce arc of
//     the same weight.
//
// CheckRewrite builds both reachability graphs and checks that they match
// edge for edge under the projection onto the original places.
//
// pflow-rs's crates/pflow-rewrite is the Rust port; both write the same
// rewritten net, compared by CID (testdata/golden.json is the contract).
package rewrite

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/pflow-xyz/go-pflow/petri"
	"github.com/pflow-xyz/go-pflow/reachability"
)

// ComplementSuffix names a complement place: the complement of p is p + "__bar".
const ComplementSuffix = "__bar"

// complementOffset is how far a complement place is drawn from its place.
const complementOffset = 40

// Bound sources, in the order they are tried.
const (
	SourceCapacity   = "capacity"
	SourceInvariant  = "p-invariant"
	DroppedZero      = "weight 0: never blocks"
	DroppedOverBound = "weight above the bound: never blocks"
)

// UnboundedError refuses an inhibitor arc on a place with no known bound: a
// zero test on an unbounded place cannot be expressed with ordinary arcs.
type UnboundedError struct {
	Place       string
	Transitions []string // the transitions it inhibits
}

func (e *UnboundedError) Error() string {
	return fmt.Sprintf("rewrite: place %q has an inhibitor arc (to %v) but no bound: it has no capacity and no semi-positive P-invariant covers it, and a zero test on an unbounded place cannot be expressed with ordinary arcs", e.Place, e.Transitions)
}

// Result is a rewritten net with the way back to the original and what was done.
type Result struct {
	Net     *petri.PetriNet
	Mapping *Mapping
	Report  *Report
}

// Mapping relates the rewritten net to the original one. Every original place
// and transition keeps its id; the rewrite only adds complement places.
type Mapping struct {
	// Places maps each place of the rewritten net to the original place it
	// stands for: itself, or for a complement the place it complements.
	Places map[string]string `json:"places"`
	// Transitions maps each transition to itself: none is added or removed.
	Transitions map[string]string `json:"transitions"`
	// Complements describes each complement place: m(c) = bound - m(of) on
	// every reachable marking.
	Complements map[string]Complement `json:"complements"`
}

// Complement is one complement place.
type Complement struct {
	Of    string `json:"of"`
	Bound int    `json:"bound"`
}

// Report says what was rewritten.
type Report struct {
	// Changed is false when the net had no read or inhibitor arc; the
	// rewritten net is then the original, unchanged.
	Changed    bool               `json:"changed"`
	ReadArcs   []ReadRewrite      `json:"read_arcs"`
	Inhibitors []InhibitorRewrite `json:"inhibitor_arcs"`
	Bounds     []Bound            `json:"bounds"`
}

// ReadRewrite is one read arc turned into a loop. Consume and Produce are the
// arcs the transition has on the place afterwards, merged with the ordinary
// arcs it already had there: it consumes max(pre, w) and gives back
// post + max(pre, w) - pre, so its enabling condition and its effect on the
// place are both unchanged.
type ReadRewrite struct {
	Transition string `json:"transition"`
	Place      string `json:"place"`
	Weight     int    `json:"weight"`
	Consume    int    `json:"consume"`
	Produce    int    `json:"produce"`
	// FromInhibitor is true for a read of a complement place that replaced
	// an inhibitor arc.
	FromInhibitor bool `json:"from_inhibitor"`
}

// InhibitorRewrite is one inhibitor arc replaced by a read of a complement.
type InhibitorRewrite struct {
	Transition string `json:"transition"`
	Place      string `json:"place"`
	Weight     int    `json:"weight"`
	// Complement and ReadWeight: m(p) < w becomes m(p__bar) >= k - w + 1.
	Complement string `json:"complement,omitempty"`
	Bound      int    `json:"bound,omitempty"`
	ReadWeight int    `json:"read_weight,omitempty"`
	// Dropped says why an inhibitor was removed without a replacement: it
	// can never block (weight 0, or a weight above the place's bound).
	Dropped string `json:"dropped,omitempty"`
}

// Bound is the bound used for one inhibited place and where it came from.
type Bound struct {
	Place      string `json:"place"`
	Complement string `json:"complement,omitempty"`
	Bound      int    `json:"bound"`
	Source     string `json:"source"`
	Initial    int    `json:"initial"`
	// Invariant is the semi-positive P-invariant y (place -> coefficient)
	// for a bound from one: y·m = Value on every reachable marking, so
	// m(p) <= floor(Value / y[p]).
	Invariant map[string]int `json:"invariant,omitempty"`
	Value     int            `json:"value,omitempty"`
}

// arcKey is one place/transition pair.
type arcKey struct{ place, transition string }

// flow is a single-colour net as integer arc weights per place/transition
// pair, aggregated the way the engine reads them: ordinary arcs add up,
// several read arcs need the largest weight, several inhibitors the smallest.
type flow struct {
	src         *petri.PetriNet
	places      []string
	transitions []string
	initial     map[string]int
	capacity    map[string]int // 0 = unbounded
	pre         map[arcKey]int // place -> transition, ordinary
	post        map[arcKey]int // transition -> place, ordinary
	read        map[arcKey]int // transition -> place, inhibitTransition
	inhibit     map[arcKey]int // place -> transition, inhibitTransition
	extra       map[string]*petri.Place
}

func whole(v float64, what string) (int, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v != math.Trunc(v) || v > 1<<40 {
		return 0, fmt.Errorf("rewrite: %s is %v; only whole numbers from 0 are supported", what, v)
	}
	return int(v), nil
}

func scalar(v []float64, what string, empty float64) (int, error) {
	switch len(v) {
	case 0:
		return whole(empty, what)
	case 1:
		return whole(v[0], what)
	}
	return 0, fmt.Errorf("rewrite: %s has %d colours; only single-colour nets are supported", what, len(v))
}

func load(net *petri.PetriNet) (*flow, error) {
	if net == nil {
		return nil, errors.New("rewrite: no net")
	}
	if len(net.Token) > 1 {
		return nil, fmt.Errorf("rewrite: the net has %d token colours; only single-colour nets are supported", len(net.Token))
	}
	f := &flow{
		src: net, initial: map[string]int{}, capacity: map[string]int{},
		pre: map[arcKey]int{}, post: map[arcKey]int{}, read: map[arcKey]int{}, inhibit: map[arcKey]int{},
		extra: map[string]*petri.Place{},
	}
	for id, p := range net.Places {
		f.places = append(f.places, id)
		m0, err := scalar(p.Initial, fmt.Sprintf("place %q's initial marking", id), 0)
		if err != nil {
			return nil, err
		}
		c, err := scalar(p.Capacity, fmt.Sprintf("place %q's capacity", id), 0)
		if err != nil {
			return nil, err
		}
		if c > 0 && m0 > c {
			return nil, fmt.Errorf("rewrite: place %q starts with %d tokens, over its capacity %d", id, m0, c)
		}
		f.initial[id], f.capacity[id] = m0, c
	}
	for id := range net.Transitions {
		if _, clash := net.Places[id]; clash {
			return nil, fmt.Errorf("rewrite: %q is both a place and a transition", id)
		}
		f.transitions = append(f.transitions, id)
	}
	sort.Strings(f.places)
	sort.Strings(f.transitions)
	for i, a := range net.Arcs {
		w, err := scalar(a.Weight, fmt.Sprintf("arc %d (%s -> %s)'s weight", i, a.Source, a.Target), 1)
		if err != nil {
			return nil, err
		}
		_, srcPlace := net.Places[a.Source]
		_, srcTrans := net.Transitions[a.Source]
		_, dstPlace := net.Places[a.Target]
		_, dstTrans := net.Transitions[a.Target]
		switch {
		case srcPlace && dstTrans:
			k := arcKey{a.Source, a.Target}
			if a.InhibitTransition {
				if old, ok := f.inhibit[k]; !ok || w < old {
					f.inhibit[k] = w
				}
			} else {
				f.pre[k] += w
			}
		case srcTrans && dstPlace:
			k := arcKey{a.Target, a.Source}
			if a.InhibitTransition {
				if w > f.read[k] {
					f.read[k] = w
				}
			} else {
				f.post[k] += w
			}
		default:
			return nil, fmt.Errorf("rewrite: arc %d (%s -> %s) does not join a place and a transition", i, a.Source, a.Target)
		}
	}
	return f, nil
}

func sortedKeys(m map[arcKey]int) []arcKey {
	out := make([]arcKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].transition != out[j].transition {
			return out[i].transition < out[j].transition
		}
		return out[i].place < out[j].place
	})
	return out
}

// readToLoop turns every read arc of f into a loop merged with the ordinary
// arcs on the same pair. fromInhibitor marks reads of complement places.
func (f *flow) readToLoop(fromInhibitor map[arcKey]bool) []ReadRewrite {
	out := []ReadRewrite{}
	for _, k := range sortedKeys(f.read) {
		w := f.read[k]
		if w <= 0 { // the engine skips a weight-0 read
			continue
		}
		pre, post := f.pre[k], f.post[k]
		consume := pre
		if w > consume {
			consume = w
		}
		produce := post + consume - pre
		f.pre[k], f.post[k] = consume, produce
		out = append(out, ReadRewrite{Transition: k.transition, Place: k.place, Weight: w, Consume: consume, Produce: produce, FromInhibitor: fromInhibitor[k]})
	}
	f.read = map[arcKey]int{}
	return out
}

// bound finds the bound of place p: its capacity, else the tightest
// semi-positive P-invariant of the original net that covers it.
func (f *flow) bound(p string, inv []reachability.Invariant) (Bound, bool) {
	b := Bound{Place: p, Initial: f.initial[p]}
	if c := f.capacity[p]; c > 0 {
		b.Bound, b.Source = c, SourceCapacity
		return b, true
	}
	found := false
	for _, y := range inv {
		c := y.Coefficients[p]
		if c <= 0 {
			continue
		}
		k := y.Value / c // y·m0 >= 0 and c > 0: floor
		if !found || k < b.Bound {
			b.Bound, b.Source, b.Value = k, SourceInvariant, y.Value
			b.Invariant = map[string]int{}
			for q, v := range y.Coefficients {
				b.Invariant[q] = v
			}
			found = true
		}
	}
	return b, found
}

// inhibitorToComplement replaces every inhibitor of f by a read of a
// complement place, adding the complement places with their mirror arcs.
func (f *flow) inhibitorToComplement() (*Mapping, []InhibitorRewrite, []Bound, map[arcKey]bool, error) {
	mapping := &Mapping{Places: map[string]string{}, Transitions: map[string]string{}, Complements: map[string]Complement{}}
	for _, p := range f.places {
		mapping.Places[p] = p
	}
	for _, t := range f.transitions {
		mapping.Transitions[t] = t
	}
	rewrites := []InhibitorRewrite{}
	bounds := []Bound{}
	fromInhibitor := map[arcKey]bool{}

	// the places that need a bound, and the transitions each inhibits
	inhibited := map[string][]string{}
	var order []string
	for _, k := range sortedKeys(f.inhibit) {
		if f.inhibit[k] <= 0 {
			continue
		}
		if _, ok := inhibited[k.place]; !ok {
			order = append(order, k.place)
		}
		inhibited[k.place] = append(inhibited[k.place], k.transition)
	}
	sort.Strings(order)

	var inv []reachability.Invariant
	invDone := false
	boundOf := map[string]Bound{}
	for _, p := range order {
		if f.capacity[p] == 0 && !invDone {
			m0 := reachability.Marking{}
			for q, v := range f.initial {
				m0[q] = v
			}
			// the original net: read and inhibitor arcs move nothing, so they
			// are not in its incidence matrix
			inv = reachability.NewInvariantAnalyzer(f.src).FindPInvariants(m0)
			invDone = true
		}
		b, ok := f.bound(p, inv)
		if !ok {
			ts := append([]string(nil), inhibited[p]...)
			sort.Strings(ts)
			return nil, nil, nil, nil, &UnboundedError{Place: p, Transitions: ts}
		}
		boundOf[p] = b
	}

	// complement places, only for places with an inhibitor that can block
	needs := map[string]bool{}
	for _, k := range sortedKeys(f.inhibit) {
		w := f.inhibit[k]
		if w > 0 && w <= boundOf[k.place].Bound {
			needs[k.place] = true
		}
	}
	for _, p := range order {
		b := boundOf[p]
		if !needs[p] {
			bounds = append(bounds, b)
			continue
		}
		c := p + ComplementSuffix
		if _, clash := f.src.Places[c]; clash {
			return nil, nil, nil, nil, fmt.Errorf("rewrite: the complement of %q would be %q, which the net already has", p, c)
		}
		if _, clash := f.src.Transitions[c]; clash {
			return nil, nil, nil, nil, fmt.Errorf("rewrite: the complement of %q would be %q, which the net already has", p, c)
		}
		b.Complement = c
		boundOf[p] = b
		bounds = append(bounds, b)
		src := f.src.Places[p]
		f.extra[c] = &petri.Place{Label: c, Initial: []float64{float64(b.Bound - b.Initial)}, X: src.X + complementOffset, Y: src.Y + complementOffset}
		f.initial[c] = b.Bound - b.Initial
		mapping.Places[c] = p
		mapping.Complements[c] = Complement{Of: p, Bound: b.Bound}
		// Mirror arcs, netted per transition: t takes what it adds to p and
		// gives back what it takes from p. Netting keeps a transition that
		// both takes from and gives to p enabled at the bound, as the
		// capacity rule (m - pre + post <= k) does.
		for _, t := range f.transitions {
			d := f.post[arcKey{p, t}] - f.pre[arcKey{p, t}]
			switch {
			case d > 0:
				f.pre[arcKey{c, t}] = d
			case d < 0:
				f.post[arcKey{c, t}] = -d
			}
		}
	}

	for _, k := range sortedKeys(f.inhibit) {
		w := f.inhibit[k]
		r := InhibitorRewrite{Transition: k.transition, Place: k.place, Weight: w}
		switch b := boundOf[k.place]; {
		case w <= 0:
			r.Dropped = DroppedZero
		case w > b.Bound:
			r.Dropped, r.Bound = DroppedOverBound, b.Bound
		default:
			// m(p) < w  <=>  m(p) <= w-1  <=>  k - m(p) >= k - w + 1
			c := b.Complement
			r.Complement, r.Bound, r.ReadWeight = c, b.Bound, b.Bound-w+1
			ck := arcKey{c, k.transition}
			if r.ReadWeight > f.read[ck] {
				f.read[ck] = r.ReadWeight
			}
			fromInhibitor[ck] = true
		}
		rewrites = append(rewrites, r)
	}
	f.inhibit = map[arcKey]int{}
	f.places = append(f.places, sortedPlaceKeys(f.extra)...)
	sort.Strings(f.places)
	return mapping, rewrites, bounds, fromInhibitor, nil
}

func sortedPlaceKeys(m map[string]*petri.Place) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// build writes f as a net. Places and transitions keep everything the
// original had; arcs are written per transition in id order: ordinary inputs,
// inhibitors, ordinary outputs, reads, each by place id.
func (f *flow) build() *petri.PetriNet {
	out := petri.NewPetriNet()
	out.Token = append([]string(nil), f.src.Token...)
	for id, p := range f.src.Places {
		cp := *p
		cp.Initial = append([]float64(nil), p.Initial...)
		cp.Capacity = append([]float64(nil), p.Capacity...)
		out.Places[id] = &cp
	}
	for id, p := range f.extra {
		cp := *p
		out.Places[id] = &cp
	}
	for id, t := range f.src.Transitions {
		ct := *t
		out.Transitions[id] = &ct
	}
	byT := func(m map[arcKey]int) map[string][]arcKey {
		g := map[string][]arcKey{}
		for _, k := range sortedKeys(m) {
			if m[k] > 0 {
				g[k.transition] = append(g[k.transition], k)
			}
		}
		return g
	}
	pre, inh, post, rd := byT(f.pre), byT(f.inhibit), byT(f.post), byT(f.read)
	for _, t := range f.transitions {
		for _, k := range pre[t] {
			out.AddArc(k.place, t, []float64{float64(f.pre[k])}, false)
		}
		for _, k := range inh[t] {
			out.AddArc(k.place, t, []float64{float64(f.inhibit[k])}, true)
		}
		for _, k := range post[t] {
			out.AddArc(t, k.place, []float64{float64(f.post[k])}, false)
		}
		for _, k := range rd[t] {
			out.AddArc(t, k.place, []float64{float64(f.read[k])}, true)
		}
	}
	return out
}

func identity(f *flow) *Mapping {
	m := &Mapping{Places: map[string]string{}, Transitions: map[string]string{}, Complements: map[string]Complement{}}
	for _, p := range f.places {
		m.Places[p] = p
	}
	for _, t := range f.transitions {
		m.Transitions[t] = t
	}
	return m
}

func copyNet(net *petri.PetriNet) *petri.PetriNet {
	f := &flow{src: net, extra: map[string]*petri.Place{}}
	out := f.build()
	for _, a := range net.Arcs {
		out.AddArc(a.Source, a.Target, append([]float64(nil), a.Weight...), a.InhibitTransition)
	}
	return out
}

// ReadToLoop turns each read arc (t reads p with weight w) into a consume arc
// p -> t and a produce arc t -> p, merged with the arcs t already has on p:
// t consumes max(pre, w) and produces post + max(pre, w) - pre. Under
// interleaving semantics (one transition fires at a time, which is how every
// pflow engine fires) the rewritten net reaches exactly the same markings by
// the same firing sequences. It does NOT preserve step or concurrent
// semantics: two transitions that read the same place could fire together in
// one step, but after the rewrite they compete for its tokens.
//
// Inhibitor arcs are left as they are. A net with no read arc is returned as
// an unchanged copy.
func ReadToLoop(net *petri.PetriNet) (*petri.PetriNet, *Report, error) {
	f, err := load(net)
	if err != nil {
		return nil, nil, err
	}
	rep := &Report{ReadArcs: []ReadRewrite{}, Inhibitors: []InhibitorRewrite{}, Bounds: []Bound{}}
	if !hasPositive(f.read) {
		return copyNet(net), rep, nil
	}
	rep.ReadArcs = f.readToLoop(nil)
	rep.Changed = true
	return f.build(), rep, nil
}

func hasPositive(m map[arcKey]int) bool {
	for _, w := range m {
		if w > 0 {
			return true
		}
	}
	return false
}

// InhibitorToComplement removes every inhibitor arc. For an inhibited place p
// with a known bound k (m(p) <= k on every reachable marking) it adds a
// complement place p__bar with initial k - m0(p) and, for every transition t,
// mirror arcs netted per transition: t takes from p__bar what it adds to p and
// gives back what it takes from p, so p + p__bar == k is a P-invariant. The
// inhibitor m(p) < w becomes a read of p__bar with weight k - w + 1, and then
// ReadToLoop runs on every read arc of the net (these and the original ones),
// so the result has ordinary arcs only.
//
// The bound comes from, in order: p's capacity; else the semi-positive
// P-invariants y of the original net with y[p] > 0, each giving
// floor(y·m0 / y[p]), the smallest taken. With neither, the rewrite is refused
// with an *UnboundedError naming p. An inhibitor of weight 0, or of a weight
// above the bound, can never block and is dropped (the report says so).
func InhibitorToComplement(net *petri.PetriNet) (*petri.PetriNet, *Mapping, *Report, error) {
	res, err := Rewrite(net)
	if err != nil {
		return nil, nil, nil, err
	}
	return res.Net, res.Mapping, res.Report, nil
}

// Rewrite applies InhibitorToComplement and ReadToLoop and returns the net
// with ordinary arcs only, the mapping back to the original and a report of
// every arc rewritten and every bound used. A net with neither kind of arc is
// returned as an unchanged copy (Report.Changed false).
func Rewrite(net *petri.PetriNet) (*Result, error) {
	f, err := load(net)
	if err != nil {
		return nil, err
	}
	rep := &Report{ReadArcs: []ReadRewrite{}, Inhibitors: []InhibitorRewrite{}, Bounds: []Bound{}}
	if !hasPositive(f.read) && len(f.inhibit) == 0 {
		return &Result{Net: copyNet(net), Mapping: identity(f), Report: rep}, nil
	}
	mapping, inh, bounds, fromInh, err := f.inhibitorToComplement()
	if err != nil {
		return nil, err
	}
	rep.Inhibitors, rep.Bounds = inh, bounds
	rep.ReadArcs = f.readToLoop(fromInh)
	rep.Changed = true
	return &Result{Net: f.build(), Mapping: mapping, Report: rep}, nil
}
