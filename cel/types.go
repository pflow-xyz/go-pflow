package cel

import (
	"strings"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
)

// ZeroAddress is the zero value of an address: what address(0) translates
// to and what an address-valued map yields for a key it does not hold.
const ZeroAddress = "0x0000000000000000000000000000000000000000"

// ZeroBytes32 is the zero bytes32: DEFAULT_ADMIN_ROLE, and what a
// bytes32-valued map yields for a key it does not hold.
const ZeroBytes32 = "0x0000000000000000000000000000000000000000000000000000000000000000"

// leafClass is how a state's value type behaves: numeric values add and
// subtract, the others are assigned.
type leafClass int

const (
	leafUnsigned leafClass = iota // uint*, and an untyped state (go-pflow's default)
	leafSigned                    // int*
	leafAddress                   // address: a "0x..." string
	leafBytes32                   // bytes32: a "0x..." string, 64 hex digits (a role id)
	leafBool                      // bool
	leafString                    // string
	leafStruct                    // a struct the schema declares in Types
	leafOpaque                    // anything else: no known zero value
)

// valueType is a parsed state type: a scalar, or map[Key]Elem.
type valueType struct {
	isMap bool
	key   string     // the key type, when isMap
	elem  *valueType // the element type, when isMap
	name  string     // the scalar type name, when !isMap
}

// parseType reads go-pflow's type strings ("uint256",
// "map[address]map[address]uint256"). A string that is not a well-formed
// map type is a scalar named by the whole string.
func parseType(s string) *valueType {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "map[") {
		if end := strings.IndexByte(s, ']'); end > len("map[") && end+1 < len(s) {
			return &valueType{isMap: true, key: s[len("map["):end], elem: parseType(s[end+1:])}
		}
	}
	return &valueType{name: s}
}

// depth is the number of map levels.
func (t *valueType) depth() int {
	n := 0
	for ; t != nil && t.isMap; t = t.elem {
		n++
	}
	return n
}

// leaf is the innermost element type.
func (t *valueType) leaf() *valueType {
	for t.isMap {
		t = t.elem
	}
	return t
}

func classOf(s *tokenmodel.Schema, name string) leafClass {
	switch {
	case name == "" || strings.HasPrefix(name, "uint"):
		return leafUnsigned
	case strings.HasPrefix(name, "int"):
		return leafSigned
	case name == "address":
		return leafAddress
	case name == "bytes32":
		return leafBytes32
	case name == "bool":
		return leafBool
	case name == "string":
		return leafString
	case s != nil && s.StructType(name) != nil:
		return leafStruct
	default:
		return leafOpaque
	}
}

func numeric(c leafClass) bool { return c == leafUnsigned || c == leafSigned }

// intKeyed reports whether a map's keys are integers (uint*/int*) rather
// than strings (address, string, anything else).
func intKeyed(key string) bool {
	return strings.HasPrefix(key, "uint") || strings.HasPrefix(key, "int")
}

// zeroCEL is the CEL text of a type's zero value, and false for a type
// whose zero value is not known (an undeclared struct). A declared
// struct's zero is a map literal of every field at its zero, in
// declaration order: {"total": 0, "revocable": false}.
func (t *valueType) zeroCEL(s *tokenmodel.Schema) (string, bool) {
	if t.isMap {
		return "{}", true
	}
	switch classOf(s, t.name) {
	case leafUnsigned, leafSigned:
		return "0", true
	case leafAddress:
		return `"` + ZeroAddress + `"`, true
	case leafBytes32:
		return `"` + ZeroBytes32 + `"`, true
	case leafBool:
		return "false", true
	case leafString:
		return `""`, true
	case leafStruct:
		st := s.StructType(t.name)
		parts := make([]string, 0, len(st.Fields))
		for _, f := range st.Fields {
			z, ok := parseType(f.Type).zeroCEL(s)
			if !ok {
				return "", false
			}
			q, err := quote(f.Name)
			if err != nil {
				return "", false
			}
			parts = append(parts, q+": "+z)
		}
		return "{" + strings.Join(parts, ", ") + "}", true
	}
	return "", false
}

// zeroValue is a type's zero value in the marking's representation, and
// nil for an opaque type (absent). A struct's zero is the empty object:
// canonical form drops zero fields, and a read of a missing field yields
// its zero.
func (t *valueType) zeroValue(s *tokenmodel.Schema) any {
	if t.isMap {
		return map[string]any{}
	}
	switch classOf(s, t.name) {
	case leafUnsigned, leafSigned:
		return int64(0)
	case leafAddress:
		return ZeroAddress
	case leafBytes32:
		return ZeroBytes32
	case leafBool:
		return false
	case leafString:
		return ""
	case leafStruct:
		return map[string]any{}
	}
	return nil
}

// fullZero is a type's zero with every struct field spelled out: what a
// guard reads for a missing key or field.
func (t *valueType) fullZero(s *tokenmodel.Schema) any {
	if !t.isMap && classOf(s, t.name) == leafStruct {
		st := s.StructType(t.name)
		out := make(map[string]any, len(st.Fields))
		for _, f := range st.Fields {
			out[f.Name] = parseType(f.Type).fullZero(s)
		}
		return out
	}
	return t.zeroValue(s)
}
