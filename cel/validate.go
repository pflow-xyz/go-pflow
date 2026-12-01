package cel

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
)

// Kind names the rule a proposed firing breaks. The strings are the ones
// the conformance vectors use, shared with pflow-rs.
type Kind string

const (
	// The proposal itself.
	UnknownTransition Kind = "unknown_transition"
	MalformedMarking  Kind = "malformed_marking"
	MalformedBindings Kind = "malformed_bindings"
	BindingShadows    Kind = "binding_shadows_state"
	// (a) enablement.
	InsufficientTokens Kind = "insufficient_tokens"
	Inhibited          Kind = "inhibited"
	CapacityExceeded   Kind = "capacity_exceeded"
	// (b) the guard.
	GuardUntranslatable Kind = "guard_untranslatable"
	GuardError          Kind = "guard_error"
	GuardFalse          Kind = "guard_false"
	// (c) the effect.
	MissingBinding  Kind = "missing_binding"
	UnsupportedArc  Kind = "unsupported_arc"
	Underflow       Kind = "underflow"
	Overflow        Kind = "overflow"
	MarkingMismatch Kind = "marking_mismatch"
)

// Violation is why a proposed firing is not valid. Place names the place
// (or, for a binding kind, the binding) the rule failed at, when there is
// one; Detail is for people and differs between implementations.
type Violation struct {
	Kind   Kind
	Place  string
	Detail string
}

func (v *Violation) Error() string {
	var b strings.Builder
	b.WriteString(string(v.Kind))
	if v.Place != "" {
		b.WriteString(" at " + v.Place)
	}
	if v.Detail != "" {
		b.WriteString(": " + v.Detail)
	}
	return b.String()
}

// ValidateFiring decides whether firing transition with bindings takes
// marking in to marking out. It returns nil when the firing is valid and
// otherwise the first *Violation, checking in this order: the proposal is
// well formed; (a) the transition is enabled; (b) its guard holds; (c) out
// is in plus the transition's effect.
//
// It computes the expected output only to compare it: the proposal carries
// out, and the validator asserts.
func ValidateFiring(net *Net, in Marking, transition string, b Bindings, out Marking) error {
	expected, v := propose(net, in, transition, b)
	if v != nil {
		return v
	}
	o, v := checkMarking(net, out, "out")
	if v != nil {
		return v
	}
	got := Canonical(net, o)
	for i := range net.Schema.States {
		id := net.Schema.States[i].ID
		if !reflect.DeepEqual(expected[id], got[id]) {
			return &Violation{Kind: MarkingMismatch, Place: id,
				Detail: fmt.Sprintf("want %s, proposed %s", show(expected[id]), show(got[id]))}
		}
	}
	return nil
}

// ProposeFiring is the output marking a valid firing must propose, in
// canonical form, or the *Violation that makes any proposal invalid: what a
// client builds a transaction with, never what a validator trusts.
func ProposeFiring(net *Net, in Marking, transition string, b Bindings) (Marking, error) {
	m, v := propose(net, in, transition, b)
	if v != nil {
		return nil, v
	}
	return m, nil
}

func propose(net *Net, in Marking, transition string, b Bindings) (Marking, *Violation) {
	s := net.Schema
	if s.ActionByID(transition) == nil {
		return nil, &Violation{Kind: UnknownTransition, Place: transition}
	}
	inN, v := checkMarking(net, in, "in")
	if v != nil {
		return nil, v
	}
	binds := make(map[string]any, len(b))
	for _, name := range sortedKeys(b) {
		n, err := normalizeJSON(b[name])
		if err != nil {
			return nil, &Violation{Kind: MalformedBindings, Place: name, Detail: err.Error()}
		}
		binds[name] = n
	}
	for _, name := range sortedKeys(binds) {
		if s.StateByID(name) != nil {
			return nil, &Violation{Kind: BindingShadows, Place: name}
		}
	}
	mk := Canonical(net, inN)

	// (a) Enablement: every token arc in, in arc order, then capacities.
	delta := map[string]int64{}
	for _, arc := range s.Arcs {
		if arc.Target == transition {
			st := s.StateByID(arc.Source)
			if st == nil || !st.IsToken() {
				continue
			}
			have, w := mk[st.ID].(int64), int64(arc.EffectiveWeight())
			switch {
			case arc.Type == tokenmodel.InhibitorArc:
				if have >= w {
					return nil, &Violation{Kind: Inhibited, Place: st.ID,
						Detail: fmt.Sprintf("holds %d, inhibitor weight %d", have, w)}
				}
			case have < w:
				return nil, &Violation{Kind: InsufficientTokens, Place: st.ID,
					Detail: fmt.Sprintf("holds %d, needs %d", have, w)}
			}
			if !arc.IsReadOnly() {
				delta[st.ID] -= w
			}
		}
		if arc.Source == transition {
			if st := s.StateByID(arc.Target); st != nil && st.IsToken() {
				delta[st.ID] += int64(arc.EffectiveWeight())
			}
		}
	}
	for i := range s.States {
		st := &s.States[i]
		if !st.IsToken() {
			continue
		}
		after := mk[st.ID].(int64) + delta[st.ID]
		if c := net.Capacity[st.ID]; c > 0 && after > c {
			return nil, &Violation{Kind: CapacityExceeded, Place: st.ID,
				Detail: fmt.Sprintf("would hold %d, capacity %d", after, c)}
		}
	}

	// (b) The guard, in CEL, over the input marking and the bindings.
	if v := checkGuard(net, mk, transition, binds); v != nil {
		return nil, v
	}

	// (c) The effect: inputs, then outputs, in arc order, as a contract
	// applies them.
	next := deepCopy(mk).(Marking)
	for i := range s.States {
		st := &s.States[i]
		if st.IsToken() {
			next[st.ID] = mk[st.ID].(int64) + delta[st.ID]
		}
	}
	for _, pass := range []bool{false, true} {
		for _, arc := range s.Arcs {
			var id string
			if !pass && arc.Target == transition {
				id = arc.Source
			} else if pass && arc.Source == transition {
				id = arc.Target
			} else {
				continue
			}
			st := s.StateByID(id)
			if st == nil || st.IsToken() {
				continue
			}
			if v := applyDataArc(next, st, arc, binds, pass); v != nil {
				return nil, v
			}
		}
	}
	return Canonical(net, next), nil
}

// applyDataArc moves an arc's value into (output) or out of (input) a data
// place: added or subtracted for a numeric value type, assigned (output) or
// cleared (input) for the others.
func applyDataArc(m Marking, st *tokenmodel.State, arc tokenmodel.Arc, binds map[string]any, output bool) *Violation {
	t := stateType(st)
	if len(arc.Keys) != t.depth() {
		return &Violation{Kind: UnsupportedArc, Place: st.ID,
			Detail: fmt.Sprintf("%d keys for %s (%d map levels)", len(arc.Keys), t.String(), t.depth())}
	}
	// The path of map keys, as the marking spells them.
	path := make([]string, len(arc.Keys))
	lvl := t
	for i, name := range arc.Keys {
		bv, ok := binds[name]
		if !ok {
			return &Violation{Kind: MissingBinding, Place: name, Detail: "an arc key of " + st.ID}
		}
		switch k := bv.(type) {
		case int64:
			if !intKeyed(lvl.key) {
				return &Violation{Kind: MalformedBindings, Place: name, Detail: "an integer key for a " + lvl.key + " key"}
			}
			path[i] = strconv.FormatInt(k, 10)
		case string:
			if intKeyed(lvl.key) {
				if _, ok := parseIntKey(k); !ok {
					return &Violation{Kind: MalformedBindings, Place: name, Detail: "not an integer key"}
				}
			}
			path[i] = k
		default:
			return &Violation{Kind: MalformedBindings, Place: name, Detail: "a map key must be an integer or a string"}
		}
		lvl = lvl.elem
	}
	leaf := t.leaf()
	class := classOf(leaf.name)

	// The value the arc carries: a literal integer, or a binding.
	vname := arc.Value
	if vname == "" {
		vname = "amount"
	}
	var value any
	if n, err := strconv.ParseInt(vname, 10, 64); err == nil {
		value = n
	} else if bv, ok := binds[vname]; ok {
		value = bv
	} else if class == leafUnsigned || class == leafSigned || output {
		return &Violation{Kind: MissingBinding, Place: vname, Detail: "the value of an arc on " + st.ID}
	}

	// Walk to the parent of the leaf, creating maps on the way.
	var parent map[string]any
	var key string
	if len(path) > 0 {
		root, _ := m[st.ID].(map[string]any)
		if root == nil {
			root = map[string]any{}
			m[st.ID] = root
		}
		parent = root
		for _, k := range path[:len(path)-1] {
			child, _ := parent[k].(map[string]any)
			if child == nil {
				child = map[string]any{}
				parent[k] = child
			}
			parent = child
		}
		key = path[len(path)-1]
	} else {
		parent, key = m, st.ID
	}
	switch class {
	case leafUnsigned, leafSigned:
		n, ok := value.(int64)
		if !ok {
			return &Violation{Kind: MalformedBindings, Place: vname, Detail: "an amount must be an integer"}
		}
		if class == leafUnsigned && n < 0 {
			return &Violation{Kind: MalformedBindings, Place: vname, Detail: "a negative amount for an unsigned place"}
		}
		cur, _ := parent[key].(int64)
		var r int64
		if output {
			if (n > 0 && cur > math.MaxInt64-n) || (n < 0 && cur < math.MinInt64-n) {
				return &Violation{Kind: Overflow, Place: st.ID}
			}
			r = cur + n
		} else {
			if (n > 0 && cur < math.MinInt64+n) || (n < 0 && cur > math.MaxInt64+n) {
				return &Violation{Kind: Overflow, Place: st.ID}
			}
			r = cur - n
		}
		if class == leafUnsigned && r < 0 {
			return &Violation{Kind: Underflow, Place: st.ID,
				Detail: fmt.Sprintf("%d - %d", cur, n)}
		}
		parent[key] = r
	default:
		if !output {
			delete(parent, key)
			if len(path) == 0 {
				m[st.ID] = leaf.zeroValue()
			}
			return nil
		}
		if err := checkValue(leaf, value); err != "" {
			return &Violation{Kind: MalformedBindings, Place: vname, Detail: err}
		}
		parent[key] = deepCopy(value)
	}
	return nil
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case Marking:
		out := Marking{}
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}

func sortedKeys[M ~map[string]any](m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func show(v any) string {
	if v == nil {
		return "nothing"
	}
	return fmt.Sprintf("%v", v)
}
