package cel

import (
	"fmt"
	"strconv"
	"sync"

	celgo "cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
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
// a variable (integer-keyed maps with integer keys) and every binding.
func Activation(net *Net, m Marking, b Bindings) map[string]any {
	act := make(map[string]any, len(m)+len(b))
	for k, v := range b {
		act[k] = v
	}
	for i := range net.Schema.States {
		st := &net.Schema.States[i]
		if v, ok := m[st.ID]; ok {
			act[st.ID] = toCEL(v, stateType(st))
		}
	}
	return act
}

func toCEL(v any, t *valueType) any {
	if t == nil || !t.isMap {
		return v
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if intKeyed(t.key) {
		out := make(map[int64]any, len(obj))
		for k, e := range obj {
			n, _ := strconv.ParseInt(k, 10, 64)
			out[n] = toCEL(e, t.elem)
		}
		return out
	}
	out := make(map[string]any, len(obj))
	for k, e := range obj {
		out[k] = toCEL(e, t.elem)
	}
	return out
}

func checkGuard(net *Net, m Marking, transition string, binds map[string]any) *Violation {
	src, ok, err := ActionGuardCEL(net.Schema, transition)
	if err != nil {
		return &Violation{Kind: GuardUntranslatable, Place: transition, Detail: err.Error()}
	}
	if !ok {
		return nil
	}
	holds, err := EvalCEL(src, Activation(net, m, Bindings(binds)))
	if err != nil {
		return &Violation{Kind: GuardError, Place: transition, Detail: err.Error()}
	}
	if !holds {
		return &Violation{Kind: GuardFalse, Place: transition, Detail: src}
	}
	return nil
}
