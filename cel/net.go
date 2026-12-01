package cel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
)

// Net is what a firing is validated against: a token-model schema (states,
// actions, arcs, guards; the JSON go-pflow's tokenmodel marshals) and
// capacities for its token places. A place's capacity is the one in
// Capacity, else its State.Capacity; zero is unbounded, as in go-pflow's
// metamodel firing rule.
type Net struct {
	Schema   *tokenmodel.Schema `json:"schema"`
	Capacity map[string]int64   `json:"capacity,omitempty"`
}

// Marking assigns each place a value: a token count (a non-negative
// integer) for a token place; for a data place a value of its declared type
// (an integer, an address string, a bool, a string, an object for a struct)
// or, for a map type, a JSON object keyed by strings (decimal strings for
// integer keys). A place or map entry that is absent holds its type's zero
// value, so two markings that differ only in explicit zeros are equal.
type Marking map[string]any

// Bindings are the transaction's named arguments: the values a guard reads
// and the arc keys and amounts a firing moves. Integers, strings
// (addresses), bools and, for a struct-valued arc, objects.
type Bindings map[string]any

// ParseMarking decodes a JSON object as a Marking, keeping integers exact.
func ParseMarking(data []byte) (Marking, error) {
	v, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("marking: want a JSON object")
	}
	return Marking(m), nil
}

// ParseBindings decodes a JSON object as Bindings, keeping integers exact.
func ParseBindings(data []byte) (Bindings, error) {
	v, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("bindings: want a JSON object")
	}
	return Bindings(m), nil
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeJSON(v)
}

// normalizeJSON turns json.Number (and Go integer and integral float
// types a caller may pass) into int64, recursively, and refuses anything
// else that is not a JSON value: a fraction, a float, an integer outside
// int64.
func normalizeJSON(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool, int64:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint32:
		return int64(x), nil
	case uint64:
		if x > math.MaxInt64 {
			return nil, fmt.Errorf("integer %d is outside int64", x)
		}
		return int64(x), nil
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > 1<<53 {
			return nil, fmt.Errorf("%v is not an integer", x)
		}
		return int64(x), nil
	case json.Number:
		n, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s is not an int64 integer", x)
		}
		return n, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			n, err := normalizeJSON(e)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = n
		}
		return out, nil
	case Marking:
		return normalizeJSON(map[string]any(x))
	case Bindings:
		return normalizeJSON(map[string]any(x))
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			n, err := normalizeJSON(e)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			out[i] = n
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported value of type %T", v)
}

// stateType is the parsed type of a state, a token place being an
// unsigned scalar.
func stateType(st *tokenmodel.State) *valueType {
	if st.IsToken() {
		return &valueType{name: "uint"}
	}
	return parseType(st.Type)
}

// isZero reports whether v is a zero value: 0, false, "", the zero
// address, null, or an object all of whose entries are zero. One rule for
// every type, so canonical forms agree across implementations.
func isZero(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case int64:
		return x == 0
	case bool:
		return !x
	case string:
		return x == "" || x == ZeroAddress || x == ZeroBytes32
	case map[string]any:
		for _, e := range x {
			if !isZero(e) {
				return false
			}
		}
		return true
	}
	return false
}

// canonical drops zero entries from objects, recursively.
func canonical(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(m))
	for k, e := range m {
		c := canonical(e)
		if !isZero(c) {
			out[k] = c
		}
	}
	return out
}

// Canonical is m's canonical form: every place of the net present, holding
// its zero value when m does not hold it (an opaque scalar, whose zero value
// is not known, is left out instead), and within each place every zero entry
// dropped.
func Canonical(net *Net, m Marking) Marking {
	out := Marking{}
	for i := range net.Schema.States {
		st := &net.Schema.States[i]
		t := stateType(st)
		c := canonical(m[st.ID])
		switch {
		case t.isMap:
			if _, ok := c.(map[string]any); !ok {
				c = map[string]any{}
			}
		case isZero(c):
			c = t.zeroValue(net.Schema)
		}
		if c != nil {
			out[st.ID] = c
		}
	}
	return out
}

// checkMarking normalizes a marking and verifies it against the net, place
// by place in name order: every place known, values exact integers, token
// counts non-negative, data values of their declared types (integer keys in
// canonical decimal).
func checkMarking(net *Net, m Marking, side string) (Marking, *Violation) {
	out := make(Marking, len(m))
	for _, id := range sortedKeys(m) {
		st := net.Schema.StateByID(id)
		if st == nil {
			return nil, &Violation{Kind: MalformedMarking, Place: id, Detail: side + ": no such place"}
		}
		v, err := normalizeJSON(m[id])
		if err != nil {
			return nil, &Violation{Kind: MalformedMarking, Place: id, Detail: side + ": " + err.Error()}
		}
		if err := checkValue(net.Schema, stateType(st), v); err != "" {
			return nil, &Violation{Kind: MalformedMarking, Place: id, Detail: side + ": " + err}
		}
		out[id] = v
	}
	return out, nil
}

func checkValue(s *tokenmodel.Schema, t *valueType, v any) string {
	if v == nil {
		return ""
	}
	if t.isMap {
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Sprintf("want an object for %s", t.String())
		}
		for _, k := range sortedKeys(obj) {
			if intKeyed(t.key) {
				if _, ok := parseIntKey(k); !ok {
					return fmt.Sprintf("key %q is not a canonical integer", k)
				}
			}
			if err := checkValue(s, t.elem, obj[k]); err != "" {
				return fmt.Sprintf("[%s]: %s", k, err)
			}
		}
		return ""
	}
	switch classOf(s, t.name) {
	case leafUnsigned:
		n, ok := v.(int64)
		if !ok {
			return "want an integer"
		}
		if n < 0 {
			return "want a non-negative integer"
		}
	case leafSigned:
		if _, ok := v.(int64); !ok {
			return "want an integer"
		}
	case leafAddress, leafBytes32, leafString:
		if _, ok := v.(string); !ok {
			return "want a string"
		}
	case leafBool:
		if _, ok := v.(bool); !ok {
			return "want a bool"
		}
	case leafStruct:
		st := s.StructType(t.name)
		obj, ok := v.(map[string]any)
		if !ok {
			return "want an object for struct " + t.name
		}
		for _, k := range sortedKeys(obj) {
			var ft string
			found := false
			for _, f := range st.Fields {
				if f.Name == k {
					ft, found = f.Type, true
					break
				}
			}
			if !found {
				return fmt.Sprintf("struct %s has no field %s", t.name, k)
			}
			if err := checkValue(s, parseType(ft), obj[k]); err != "" {
				return fmt.Sprintf(".%s: %s", k, err)
			}
		}
	}
	return ""
}

// parseIntKey reads a canonical decimal integer key ("0", "7", "-3"; not
// "07", "+7" or "").
func parseIntKey(k string) (int64, bool) {
	n, err := strconv.ParseInt(k, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != k {
		return 0, false
	}
	return n, true
}

func (t *valueType) String() string {
	if t.isMap {
		return "map[" + t.key + "]" + t.elem.String()
	}
	return t.name
}
