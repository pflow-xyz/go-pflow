package cel

import (
	"strings"
)

// ZeroAddress is the zero value of an address: what address(0) translates
// to and what an address-valued map yields for a key it does not hold.
const ZeroAddress = "0x0000000000000000000000000000000000000000"

// leafClass is how a state's value type behaves: numeric values add and
// subtract, the others are assigned.
type leafClass int

const (
	leafUnsigned leafClass = iota // uint*, and an untyped state (go-pflow's default)
	leafSigned                    // int*
	leafAddress                   // address: a "0x..." string
	leafBool                      // bool
	leafString                    // string
	leafOpaque                    // anything else (a struct such as VestingSchedule)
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

func classOf(name string) leafClass {
	switch {
	case name == "" || strings.HasPrefix(name, "uint"):
		return leafUnsigned
	case strings.HasPrefix(name, "int"):
		return leafSigned
	case name == "address":
		return leafAddress
	case name == "bool":
		return leafBool
	case name == "string":
		return leafString
	default:
		return leafOpaque
	}
}

// intKeyed reports whether a map's keys are integers (uint*/int*) rather
// than strings (address, string, anything else).
func intKeyed(key string) bool {
	return strings.HasPrefix(key, "uint") || strings.HasPrefix(key, "int")
}

// zeroCEL is the CEL text of a type's zero value, and false for a type
// whose zero value is not known (an opaque struct).
func (t *valueType) zeroCEL() (string, bool) {
	if t.isMap {
		return "{}", true
	}
	switch classOf(t.name) {
	case leafUnsigned, leafSigned:
		return "0", true
	case leafAddress:
		return `"` + ZeroAddress + `"`, true
	case leafBool:
		return "false", true
	case leafString:
		return `""`, true
	}
	return "", false
}

// zeroValue is a type's zero value in the marking's representation, and
// nil for an opaque type (absent).
func (t *valueType) zeroValue() any {
	if t.isMap {
		return map[string]any{}
	}
	switch classOf(t.name) {
	case leafUnsigned, leafSigned:
		return int64(0)
	case leafAddress:
		return ZeroAddress
	case leafBool:
		return false
	case leafString:
		return ""
	}
	return nil
}
