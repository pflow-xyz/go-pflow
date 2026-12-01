package cel

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/guard"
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
	// Access.
	Unauthorized Kind = "unauthorized"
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
//
// CustomError is the custom error the standard mandates for the refusal, when it
// has one, as every contract backend reverts: for Unauthorized,
// OpenZeppelin's OwnableUnauthorizedAccount or
// AccessControlUnauthorizedAccount (when the schema declares it); for
// GuardFalse, the Action.Errors entry of the first guard clause (top-level
// && conjunct, in order) that does not hold. Empty otherwise.
type Violation struct {
	Kind        Kind
	Place       string
	Detail      string
	CustomError string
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
// well formed; (a) the transition is enabled; the caller passes its access
// modifier (else Unauthorized); (b) its guard holds; (c) out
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
	action := s.ActionByID(transition)
	for _, d := range action.Bindings {
		bv, ok := binds[d.Name]
		if !ok {
			return nil, &Violation{Kind: MissingBinding, Place: d.Name,
				Detail: fmt.Sprintf("declared %s binding of %s", d.Source, transition)}
		}
		if err := checkValue(s, &valueType{name: d.Type}, bv); err != "" {
			return nil, &Violation{Kind: MalformedBindings, Place: d.Name, Detail: err}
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
		c, ok := net.Capacity[st.ID]
		if !ok {
			c = st.Capacity
		}
		if c > 0 && after > c {
			return nil, &Violation{Kind: CapacityExceeded, Place: st.ID,
				Detail: fmt.Sprintf("would hold %d, capacity %d", after, c)}
		}
	}

	// Access, then (b) the guard, in CEL, over the input marking and the
	// bindings.
	acc, err := accessGuard(s, action)
	if err != nil {
		return nil, &Violation{Kind: GuardUntranslatable, Place: transition, Detail: err.Error()}
	}
	if acc != nil {
		if v := checkNode(s, acc, mk, binds, transition, Unauthorized); v != nil {
			if v.Kind == Unauthorized {
				v.CustomError = accessError(s, action)
			}
			return nil, v
		}
	}
	g, err := actionGuard(s, action)
	if err != nil {
		return nil, &Violation{Kind: GuardUntranslatable, Place: transition, Detail: err.Error()}
	}
	if g != nil {
		if v := checkNode(s, g, mk, binds, transition, GuardFalse); v != nil {
			if v.Kind == GuardFalse {
				v.CustomError = clauseError(s, action, g, mk, binds)
			}
			return nil, v
		}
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
			apply := applyDataArc
			if arc.Batch {
				apply = applyBatchArc
			}
			if v := apply(s, next, st, arc, binds, pass); v != nil {
				return nil, v
			}
		}
	}
	return Canonical(net, next), nil
}

// arcValueName is the value an arc carries: Arc.Value or, when it names
// none, the default for the place's value type, as every contract backend
// reads a value-less arc: "to" into an address place, "isApproved" (when
// the transaction binds it, else the literal "true") into a bool place, and
// "amount" otherwise.
func arcValueName(s *tokenmodel.Schema, arc tokenmodel.Arc, binds map[string]any) string {
	if arc.Value != "" {
		return arc.Value
	}
	st := s.StateByID(arc.Target)
	if st == nil {
		st = s.StateByID(arc.Source)
	}
	if st != nil {
		switch classOf(s, stateType(st).leaf().name) {
		case leafAddress:
			return "to"
		case leafBool:
			if _, ok := binds["isApproved"]; ok {
				return "isApproved"
			}
			return "true"
		}
	}
	return "amount"
}

// arcLiteral reads a literal arc value: an integer, true or false.
func arcLiteral(v string) (any, bool) {
	switch v {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, true
	}
	return nil, false
}

// applyBatchArc applies a batch arc once per element of its array bindings
// (among its keys and value), scalar bindings repeated.
func applyBatchArc(s *tokenmodel.Schema, m Marking, st *tokenmodel.State, arc tokenmodel.Arc, binds map[string]any, output bool) *Violation {
	vname := arcValueName(s, arc, binds)
	names := append([]string{}, arc.Keys...)
	if _, lit := arcLiteral(vname); !lit {
		names = append(names, vname)
	}
	n, first := -1, ""
	for _, name := range names {
		a, ok := binds[name].([]any)
		if !ok {
			continue
		}
		if n < 0 {
			n, first = len(a), name
		} else if len(a) != n {
			return &Violation{Kind: MalformedBindings, Place: name,
				Detail: fmt.Sprintf("%d elements, %s has %d", len(a), first, n)}
		}
	}
	if n < 0 {
		return applyDataArc(s, m, st, arc, binds, output)
	}
	for i := 0; i < n; i++ {
		b := make(map[string]any, len(binds))
		for k, v := range binds {
			b[k] = v
		}
		for _, name := range names {
			if a, ok := binds[name].([]any); ok {
				b[name] = a[i]
			}
		}
		if v := applyDataArc(s, m, st, arc, b, output); v != nil {
			return v
		}
	}
	return nil
}

// applyDataArc moves an arc's value into (output) or out of (input) a data
// place: added or subtracted for a numeric value type, assigned (output) or
// cleared (input) for the others.
func applyDataArc(s *tokenmodel.Schema, m Marking, st *tokenmodel.State, arc tokenmodel.Arc, binds map[string]any, output bool) *Violation {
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
	class := classOf(s, leaf.name)

	// The value the arc carries: a literal, or a binding.
	vname := arcValueName(s, arc, binds)
	value, have := arcLiteral(vname)
	if !have {
		value, have = binds[vname]
	}
	if !have && (numeric(class) || output) {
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
	if numeric(class) {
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
		return nil
	}
	if !output {
		delete(parent, key)
		if len(path) == 0 {
			m[st.ID] = leaf.zeroValue(s)
		}
		return nil
	}
	if err := checkValue(s, leaf, value); err != "" {
		return &Violation{Kind: MalformedBindings, Place: vname, Detail: err}
	}
	parent[key] = canonical(deepCopy(value))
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

// accessError is the custom error a refused access modifier reverts with,
// when the schema declares OpenZeppelin's.
func accessError(s *tokenmodel.Schema, a *tokenmodel.Action) string {
	var e string
	switch {
	case a.Access == "onlyOwner":
		e = "OwnableUnauthorizedAccount"
	case strings.HasPrefix(a.Access, "onlyRole("):
		e = "AccessControlUnauthorizedAccount"
	default:
		return ""
	}
	for _, d := range s.Errors {
		if d.ID == e {
			return e
		}
	}
	return ""
}

// conjuncts are a guard's top-level && conjuncts, in order.
func conjuncts(n guard.Node) []guard.Node {
	if b, ok := n.(*guard.BinaryOp); ok && b.Op == "&&" {
		return append(conjuncts(b.Left), conjuncts(b.Right)...)
	}
	return []guard.Node{n}
}

// FailingClause is the first clause (1-based top-level && conjunct of the
// desugared guard, in order) that does not evaluate to true in CEL; 0 when
// every clause holds.
func FailingClause(s *tokenmodel.Schema, g guard.Node, m Marking, binds map[string]any) int {
	for i, c := range conjuncts(g) {
		if checkNode(s, c, m, binds, "", GuardFalse) != nil {
			return i + 1
		}
	}
	return 0
}

// clauseError is the custom error of the first failing clause, if the
// action maps one.
func clauseError(s *tokenmodel.Schema, a *tokenmodel.Action, g guard.Node, m Marking, binds map[string]any) string {
	if len(a.Errors) == 0 {
		return ""
	}
	n := FailingClause(s, g, m, binds)
	for _, e := range a.Errors {
		if e.Clause == n {
			return e.Error
		}
	}
	return ""
}
