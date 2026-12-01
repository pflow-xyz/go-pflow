package cel

import (
	"fmt"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
)

// Unit is the marking of no places: the monoidal unit that every initial
// marking is built out of.
func Unit() Marking { return Marking{} }

// Point is the marking a single place starts in, a point I -> P from the
// unit into that place's state space: its declared initial value (a token
// count, or a data value) or, when it declares none, its type's zero value.
// An opaque type with no initial value has no point to pick and contributes
// nothing.
func Point(st tokenmodel.State) Marking {
	return pointIn(nil, st)
}

// pointIn is Point with the schema's struct types known.
func pointIn(s *tokenmodel.Schema, st tokenmodel.State) Marking {
	t := stateType(&st)
	var v any
	if st.IsToken() {
		// tokenmodel's InitialTokens does not read a json.Number.
		n, err := normalizeJSON(st.Initial)
		if _, isInt := n.(int64); err != nil || !isInt {
			n = int64(0)
		}
		v = n
	} else if st.Initial != nil {
		n, err := normalizeJSON(st.Initial)
		if err == nil {
			v = canonical(n)
		}
	}
	if v == nil || (!t.isMap && isZero(v)) {
		v = t.zeroValue(s)
	}
	if v == nil {
		return Unit()
	}
	return Marking{st.ID: v}
}

// Tensor is the marking of two disjoint sets of places side by side (the
// monoidal product). It refuses markings that share a place: a place has one
// initial value.
func Tensor(a, b Marking) (Marking, error) {
	out := make(Marking, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("place %q is in both markings", k)
		}
		out[k] = v
	}
	return out, nil
}

// InitialMarking is the net's initial marking, a pure value: the tensor of
// every place's Point, in declaration order. Genesis is not a special case:
// it is this value, and the first transaction is validated against it like
// any other.
func InitialMarking(net *Net) (Marking, error) {
	m := Unit()
	for _, st := range net.Schema.States {
		var err error
		if m, err = Tensor(m, pointIn(net.Schema, st)); err != nil {
			return nil, err
		}
	}
	return Canonical(net, m), nil
}
