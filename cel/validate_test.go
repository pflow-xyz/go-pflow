package cel

import (
	"errors"
	"testing"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/dsl"
)

// erc20 is go-pflow's examples/erc ERC-20 as it stood at 2a9a0e5 (a main
// package, so not importable), with no caller == from guard: the net the
// conformance vectors carry. examples/erc has since been fixed.
func erc20() *Net {
	s := dsl.Build("ERC20Token").
		Version("ERC-020:1.0.0").
		Data("totalSupply", "uint256").
		Data("balances", "map[address]uint256").Exported().
		Data("allowances", "map[address]map[address]uint256").Exported().
		Action("transfer").Guard("balances[from] >= amount && to != address(0)").
		Action("approve").
		Action("transferFrom").Guard("balances[from] >= amount && allowances[from][caller] >= amount").
		Action("mint").Guard("to != address(0)").
		Action("burn").Guard("balances[from] >= amount").
		Flow("balances", "transfer").Keys("from").
		Flow("transfer", "balances").Keys("to").
		Flow("approve", "allowances").Keys("owner", "spender").
		Flow("balances", "transferFrom").Keys("from").
		Flow("allowances", "transferFrom").Keys("from", "caller").
		Flow("transferFrom", "balances").Keys("to").
		Flow("mint", "balances").Keys("to").
		Flow("mint", "totalSupply").
		Flow("balances", "burn").Keys("from").
		Flow("totalSupply", "burn").
		MustSchema()
	return &Net{Schema: s}
}

const alice, bob = "0x00000000000000000000000000000000000000a1", "0x00000000000000000000000000000000000000b0"

func kindOf(err error) Kind {
	var v *Violation
	if errors.As(err, &v) {
		return v.Kind
	}
	return ""
}

func TestERC20Transfer(t *testing.T) {
	net := erc20()
	in := Marking{"totalSupply": 10, "balances": map[string]any{alice: 10}}
	b := Bindings{"from": alice, "to": bob, "amount": 3}
	out, err := ProposeFiring(net, in, "transfer", b)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateFiring(net, in, "transfer", b, out); err != nil {
		t.Fatalf("valid transfer rejected: %v", err)
	}
	want := Marking{"totalSupply": 10, "balances": map[string]any{alice: 7, bob: 3}}
	if err := ValidateFiring(net, in, "transfer", b, want); err != nil {
		t.Fatalf("hand-written output rejected: %v", err)
	}
	tampered := Marking{"totalSupply": 10, "balances": map[string]any{alice: 7, bob: 4}}
	if k := kindOf(ValidateFiring(net, in, "transfer", b, tampered)); k != MarkingMismatch {
		t.Fatalf("tampered output: got %q", k)
	}
	b["amount"] = 11
	if k := kindOf(ValidateFiring(net, in, "transfer", b, in)); k != GuardFalse {
		t.Fatalf("overdraft: got %q", k)
	}
}

func TestGuardCEL(t *testing.T) {
	src, ok, err := ActionGuardCEL(erc20().Schema, "transferFrom")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := `(((from in balances ? balances[from] : 0) >= amount) && ((caller in (from in allowances ? allowances[from] : {}) ? (from in allowances ? allowances[from] : {})[caller] : 0) >= amount))`
	if src != want {
		t.Fatalf("got  %s\nwant %s", src, want)
	}
}

func TestInitialMarkingIsTensorOfPoints(t *testing.T) {
	s := tokenmodel.NewSchema("n")
	s.AddTokenState("slots", 3)
	s.AddDataState("supply", "uint256", 100, false)
	s.AddDataState("owners", "map[uint256]address", nil, false)
	m, err := InitialMarking(&Net{Schema: s})
	if err != nil {
		t.Fatal(err)
	}
	if m["slots"] != int64(3) || m["supply"] != int64(100) || len(m["owners"].(map[string]any)) != 0 {
		t.Fatalf("got %v", m)
	}
	if _, err := Tensor(Point(s.States[0]), Point(s.States[0])); err == nil {
		t.Fatal("a place tensored with itself must be refused")
	}
}
