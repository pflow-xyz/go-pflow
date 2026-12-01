package cel

import (
	"fmt"
	"strings"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/guard"
)

// Access control in the net, as pflow-rs's pflow_tokenmodel::acl: the ACL
// state is places (owner: address; roles: map[bytes32]map[address]bool;
// roleAdmin: map[bytes32]bytes32), an action's Access modifier desugars to
// a guard conjunct over them, and guards may read them through built-ins:
//
//	onlyOwner        ->  caller == owner
//	onlyRole(R)      ->  hasRole(R, caller)  ->  roles[R][caller]
//	hasRole(r, a)    ->  roles[r][a]
//	getRoleAdmin(r)  ->  roleAdmin[r]
//	MINTER_ROLE      ->  "0x9f2d…"   (a declared role's bytes32 id)

const (
	aclOwner     = "owner"
	aclRoles     = "roles"
	aclRoleAdmin = "roleAdmin"
	aclCaller    = "caller"

	rolesType     = "map[bytes32]map[address]bool"
	roleAdminType = "map[bytes32]bytes32"
)

type aclError struct{ msg string }

func (e *aclError) Error() string { return e.msg }

func aclErr(format string, args ...any) error {
	return &aclError{msg: fmt.Sprintf(format, args...)}
}

// compileGuard parses a guard; nil for an empty (or all-whitespace) one.
func compileGuard(expr string) (guard.Node, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, nil
	}
	c, err := guard.Compile(expr)
	if err != nil {
		return nil, err
	}
	return c.AST(), nil
}

func needState(s *tokenmodel.Schema, id, typ, what string) error {
	st := s.StateByID(id)
	switch {
	case st == nil:
		return aclErr("%s needs a place %s: %s", what, id, typ)
	case st.IsToken():
		return aclErr("%s needs place %s: %s, but %s is a token place", what, id, typ, id)
	case st.Type != typ:
		return aclErr("%s needs place %s: %s, but %s is %s", what, id, typ, id, st.Type)
	}
	return nil
}

// desugar rewrites the ACL built-ins in a guard: hasRole(r, a) to
// roles[r][a], getRoleAdmin(r) to roleAdmin[r], and a declared role's name
// to its bytes32 id (a string literal). Everything else is unchanged.
func desugar(n guard.Node, s *tokenmodel.Schema) (guard.Node, error) {
	switch x := n.(type) {
	case *guard.CallExpr:
		switch x.Func {
		case "hasRole":
			if err := needState(s, aclRoles, rolesType, "hasRole"); err != nil {
				return nil, err
			}
			if len(x.Args) != 2 {
				return nil, aclErr("hasRole takes (role, account)")
			}
			r, err := desugar(x.Args[0], s)
			if err != nil {
				return nil, err
			}
			a, err := desugar(x.Args[1], s)
			if err != nil {
				return nil, err
			}
			return &guard.IndexExpr{Object: &guard.IndexExpr{Object: &guard.Identifier{Name: aclRoles}, Index: r}, Index: a}, nil
		case "getRoleAdmin":
			if err := needState(s, aclRoleAdmin, roleAdminType, "getRoleAdmin"); err != nil {
				return nil, err
			}
			if len(x.Args) != 1 {
				return nil, aclErr("getRoleAdmin takes (role)")
			}
			r, err := desugar(x.Args[0], s)
			if err != nil {
				return nil, err
			}
			return &guard.IndexExpr{Object: &guard.Identifier{Name: aclRoleAdmin}, Index: r}, nil
		}
		args := make([]guard.Node, len(x.Args))
		for i, a := range x.Args {
			d, err := desugar(a, s)
			if err != nil {
				return nil, err
			}
			args[i] = d
		}
		return &guard.CallExpr{Func: x.Func, Args: args}, nil
	case *guard.Identifier:
		if r := s.RoleByName(x.Name); r != nil && s.StateByID(x.Name) == nil {
			return &guard.StringLit{Value: r.ID}, nil
		}
		return x, nil
	case *guard.BinaryOp:
		l, err := desugar(x.Left, s)
		if err != nil {
			return nil, err
		}
		r, err := desugar(x.Right, s)
		if err != nil {
			return nil, err
		}
		return &guard.BinaryOp{Op: x.Op, Left: l, Right: r}, nil
	case *guard.UnaryOp:
		o, err := desugar(x.Operand, s)
		if err != nil {
			return nil, err
		}
		return &guard.UnaryOp{Op: x.Op, Operand: o}, nil
	case *guard.IndexExpr:
		o, err := desugar(x.Object, s)
		if err != nil {
			return nil, err
		}
		i, err := desugar(x.Index, s)
		if err != nil {
			return nil, err
		}
		return &guard.IndexExpr{Object: o, Index: i}, nil
	case *guard.FieldExpr:
		o, err := desugar(x.Object, s)
		if err != nil {
			return nil, err
		}
		return &guard.FieldExpr{Object: o, Field: x.Field}, nil
	}
	return n, nil
}

// accessGuard is the guard conjunct an action's Access modifier desugars
// to, or nil when anyone may fire it.
func accessGuard(s *tokenmodel.Schema, a *tokenmodel.Action) (guard.Node, error) {
	n, err := compileGuard(a.Access)
	if err != nil {
		return nil, aclErr("access %q: %v", a.Access, err)
	}
	if n == nil {
		return nil, nil
	}
	switch x := n.(type) {
	case *guard.Identifier:
		if x.Name == "onlyOwner" {
			if err := needState(s, aclOwner, "address", "onlyOwner"); err != nil {
				return nil, err
			}
			return &guard.BinaryOp{Op: "==", Left: &guard.Identifier{Name: aclCaller}, Right: &guard.Identifier{Name: aclOwner}}, nil
		}
	case *guard.CallExpr:
		if x.Func == "onlyRole" && len(x.Args) == 1 {
			if id, ok := x.Args[0].(*guard.Identifier); ok {
				if s.RoleByName(id.Name) == nil && strings.HasSuffix(id.Name, "_ROLE") {
					return nil, aclErr("onlyRole(%s): no such role declared", id.Name)
				}
			}
			return desugar(&guard.CallExpr{Func: "hasRole", Args: []guard.Node{x.Args[0], &guard.Identifier{Name: aclCaller}}}, s)
		}
	}
	return nil, aclErr("access %q: want onlyOwner or onlyRole(ROLE)", a.Access)
}

// actionGuard is an action's own guard, parsed and desugared (no access
// conjunct); nil when it has none.
func actionGuard(s *tokenmodel.Schema, a *tokenmodel.Action) (guard.Node, error) {
	n, err := compileGuard(a.Guard)
	if err != nil {
		return nil, aclErr("guard of %s: %v", a.ID, err)
	}
	if n == nil {
		return nil, nil
	}
	return desugar(n, s)
}
