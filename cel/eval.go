package cel

import (
	"fmt"
	"strconv"
	"sync"

	celgo "cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/guard"
)

var (
	envOnce sync.Once
	env     *celgo.Env
	envErr  error
)

// celEnv is one environment for every guard: no declarations, so a guard is
// parsed and run unchecked, its identifiers resolved from the activation.
// CEL has no loops or recursion, so evaluation is bounded by the
// expression's size.
func celEnv() (*celgo.Env, error) {
	envOnce.Do(func() { env, envErr = celgo.NewEnv() })
	return env, envErr
}

// EvalCEL evaluates CEL source over an activation (names to values as
// Activation builds them) and requires a bool.
func EvalCEL(source string, activation map[string]any) (bool, error) {
	e, err := celEnv()
	if err != nil {
		return false, err
	}
	ast, iss := e.Parse(source)
	if iss != nil && iss.Err() != nil {
		return false, iss.Err()
	}
	prg, err := e.Program(ast)
	if err != nil {
		return false, err
	}
	out, _, err := prg.Eval(activation)
	if err != nil {
		return false, err
	}
	b, ok := out.(types.Bool)
	if !ok {
		return false, fmt.Errorf("guard evaluated to %s, not a bool", out.Type().TypeName())
	}
	return bool(b), nil
}

// Activation is what a guard sees: every place of the canonical marking as
// a variable (integer-keyed maps with integer keys, a declared struct with
// every field, missing ones at their zero) and every binding.
func Activation(net *Net, m Marking, b Bindings) map[string]any {
	return activation(net.Schema, m, b)
}

func activation(s *tokenmodel.Schema, m Marking, b Bindings) map[string]any {
	act := make(map[string]any, len(m)+len(b))
	for k, v := range b {
		act[k] = v
	}
	for i := range s.States {
		st := &s.States[i]
		if v, ok := m[st.ID]; ok {
			act[st.ID] = toCEL(s, v, stateType(st))
		}
	}
	return act
}

func toCEL(s *tokenmodel.Schema, v any, t *valueType) any {
	if t == nil {
		return v
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if !t.isMap {
		st := s.StructType(t.name)
		if st == nil {
			return v
		}
		out := make(map[string]any, len(st.Fields))
		for _, f := range st.Fields {
			ft := parseType(f.Type)
			if e, ok := obj[f.Name]; ok {
				out[f.Name] = toCEL(s, e, ft)
			} else {
				out[f.Name] = toCEL(s, ft.fullZero(s), ft)
			}
		}
		return out
	}
	if intKeyed(t.key) {
		out := make(map[int64]any, len(obj))
		for k, e := range obj {
			n, _ := strconv.ParseInt(k, 10, 64)
			out[n] = toCEL(s, e, t.elem)
		}
		return out
	}
	out := make(map[string]any, len(obj))
	for k, e := range obj {
		out[k] = toCEL(s, e, t.elem)
	}
	return out
}

// checkNode evaluates a desugared guard (or access conjunct) in CEL over
// the canonical marking and the bindings: nil when it holds, else the
// violation, with falseKind when it evaluates to false.
func checkNode(s *tokenmodel.Schema, n guard.Node, m Marking, binds map[string]any, transition string, falseKind Kind) *Violation {
	src, err := GuardToCEL(n, s)
	if err != nil {
		return &Violation{Kind: GuardUntranslatable, Place: transition, Detail: err.Error()}
	}
	holds, err := EvalCEL(src, activation(s, m, Bindings(binds)))
	if err != nil {
		return &Violation{Kind: GuardError, Place: transition, Detail: err.Error()}
	}
	if !holds {
		return &Violation{Kind: falseKind, Place: transition, Detail: src}
	}
	return nil
}
