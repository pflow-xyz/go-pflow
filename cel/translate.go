package cel

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/guard"
)

// TranslateError is a guard that has no CEL form: a float literal, a
// function CEL does not have, an identifier CEL reserves.
type TranslateError struct{ Reason string }

func (e *TranslateError) Error() string { return "guard has no CEL form: " + e.Reason }

func untranslatable(format string, args ...any) error {
	return &TranslateError{Reason: fmt.Sprintf(format, args...)}
}

// celReserved are the words CEL's grammar keeps, which an identifier or a
// field name may not be.
var celReserved = map[string]bool{
	"true": true, "false": true, "null": true, "in": true, "as": true,
	"break": true, "const": true, "continue": true, "else": true, "for": true,
	"function": true, "if": true, "import": true, "let": true, "loop": true,
	"package": true, "namespace": true, "return": true, "var": true,
	"void": true, "while": true,
}

var celBinary = map[string]bool{
	"&&": true, "||": true, "==": true, "!=": true, "<": true, "<=": true,
	">": true, ">=": true, "+": true, "-": true, "*": true, "/": true, "%": true,
}

// GuardToCEL writes a guard AST (go-pflow's tokenmodel/guard, the AST
// codegen/solidity translates) as CEL source. The schema says which
// identifiers are maps and what their values are, so that a read of a key a
// map does not hold yields the value type's zero, as contract storage does,
// instead of CEL's "no such key" error:
//
//	balances[from]  ->  (from in balances ? balances[from] : 0)
//
// The text is the same, byte for byte, as pflow-rs's pflow_cel::guard_to_cel
// writes for the same AST: every operation fully parenthesized, one space
// around binary operators, strings double-quoted.
func GuardToCEL(n guard.Node, s *tokenmodel.Schema) (string, error) {
	var b strings.Builder
	if err := emit(&b, n, s); err != nil {
		return "", err
	}
	return b.String(), nil
}

// ActionGuardCEL translates an action's guard, desugared (hasRole,
// getRoleAdmin, role names; see acl.go): ("", false, nil) when the action
// has none.
func ActionGuardCEL(s *tokenmodel.Schema, actionID string) (string, bool, error) {
	a := s.ActionByID(actionID)
	if a == nil {
		return "", false, fmt.Errorf("no action %q", actionID)
	}
	n, err := actionGuard(s, a)
	if err != nil {
		return "", false, untranslatable("%v", err)
	}
	if n == nil {
		return "", false, nil
	}
	text, err := GuardToCEL(n, s)
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

// ActionAccessCEL translates an action's access modifier as the CEL
// conjunct it desugars to (onlyOwner: caller == owner; onlyRole(R):
// roles[R][caller]): ("", false, nil) when anyone may fire it.
func ActionAccessCEL(s *tokenmodel.Schema, actionID string) (string, bool, error) {
	a := s.ActionByID(actionID)
	if a == nil {
		return "", false, fmt.Errorf("no action %q", actionID)
	}
	n, err := accessGuard(s, a)
	if err != nil {
		return "", false, untranslatable("%v", err)
	}
	if n == nil {
		return "", false, nil
	}
	text, err := GuardToCEL(n, s)
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

func emit(b *strings.Builder, n guard.Node, s *tokenmodel.Schema) error {
	switch x := n.(type) {
	case *guard.BinaryOp:
		if !celBinary[x.Op] {
			return untranslatable("operator %q", x.Op)
		}
		b.WriteString("(")
		if err := emit(b, x.Left, s); err != nil {
			return err
		}
		b.WriteString(" " + x.Op + " ")
		if err := emit(b, x.Right, s); err != nil {
			return err
		}
		b.WriteString(")")
	case *guard.UnaryOp:
		if x.Op != "!" && x.Op != "-" {
			return untranslatable("operator %q", x.Op)
		}
		b.WriteString("(" + x.Op)
		if err := emit(b, x.Operand, s); err != nil {
			return err
		}
		b.WriteString(")")
	case *guard.IndexExpr:
		obj, err := GuardToCEL(x.Object, s)
		if err != nil {
			return err
		}
		key, err := GuardToCEL(x.Index, s)
		if err != nil {
			return err
		}
		if t := typeOf(x.Object, s); t != nil && t.isMap {
			if zero, ok := t.elem.zeroCEL(s); ok {
				b.WriteString("(" + key + " in " + obj + " ? " + obj + "[" + key + "] : " + zero + ")")
				return nil
			}
		}
		b.WriteString(obj + "[" + key + "]")
	case *guard.FieldExpr:
		if err := checkName(x.Field, "field"); err != nil {
			return err
		}
		if err := emit(b, x.Object, s); err != nil {
			return err
		}
		b.WriteString("." + x.Field)
	case *guard.CallExpr:
		return emitCall(b, x, s)
	case *guard.Identifier:
		if err := checkName(x.Name, "identifier"); err != nil {
			return err
		}
		b.WriteString(x.Name)
	case *guard.NumberLit:
		b.WriteString(strconv.FormatInt(x.Value, 10))
	case *guard.FloatLit:
		return untranslatable("float literal %s (guards compute in integers)", x.String())
	case *guard.StringLit:
		q, err := quote(x.Value)
		if err != nil {
			return err
		}
		b.WriteString(q)
	case *guard.BoolLit:
		if x.Value {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	default:
		return untranslatable("node %T", n)
	}
	return nil
}

func emitCall(b *strings.Builder, c *guard.CallExpr, s *tokenmodel.Schema) error {
	switch c.Func {
	case "address":
		if len(c.Args) == 1 {
			if n, ok := c.Args[0].(*guard.NumberLit); ok && n.Value >= 0 {
				b.WriteString(fmt.Sprintf(`"0x%040x"`, n.Value))
				return nil
			}
		}
		return untranslatable("address() takes one non-negative integer literal")
	case "len":
		if len(c.Args) != 1 {
			return untranslatable("len() takes one argument")
		}
		b.WriteString("size(")
		if err := emit(b, c.Args[0], s); err != nil {
			return err
		}
		b.WriteString(")")
		return nil
	}
	return untranslatable("function %s() (CEL has no such function; a validator cannot call contract code)", c.Func)
}

func checkName(name, what string) error {
	if celReserved[name] {
		return untranslatable("%s %q is a CEL reserved word", what, name)
	}
	return nil
}

// quote writes a CEL double-quoted string literal. Control characters have
// no portable escape in both CEL parsers, so they are refused.
func quote(v string) (string, error) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			return "", untranslatable("control character %U in a string literal", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// typeOf is the value type of an expression when the schema says it: a data
// state named by an identifier, an index into one, or a field of a declared
// struct; nil otherwise.
func typeOf(n guard.Node, s *tokenmodel.Schema) *valueType {
	switch x := n.(type) {
	case *guard.Identifier:
		if st := s.StateByID(x.Name); st != nil {
			return stateType(st)
		}
	case *guard.IndexExpr:
		if t := typeOf(x.Object, s); t != nil && t.isMap {
			return t.elem
		}
	case *guard.FieldExpr:
		if t := typeOf(x.Object, s); t != nil && !t.isMap {
			if st := s.StructType(t.name); st != nil {
				for _, f := range st.Fields {
					if f.Name == x.Field {
						return parseType(f.Type)
					}
				}
			}
		}
	}
	return nil
}
