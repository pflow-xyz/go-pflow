package main

import (
	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/dsl"
)

// NewERC020 creates an ERC-20 fungible token schema.
//
// States:
//   - totalSupply: aggregate token supply
//   - balances: map of address → token count
//   - allowances: map of owner → spender → approved amount
//
// Actions:
//   - transfer: move the caller's tokens to another address
//   - approve: set (not add to) the caller's allowance for a spender
//   - transferFrom: spend allowance on behalf of owner
//   - mint: create new tokens
//   - burn: destroy the caller's tokens
//
// Authorization follows EIP-20: transfer moves the caller's own tokens
// (from == caller), approve sets the caller's allowance (owner == caller) and
// overwrites the old value, and transferFrom is the only path that moves
// someone else's tokens, spending their allowance.
//
// approve is a set, written as a token flow: the binding current is pinned to
// the stored allowance by the guard (current == allowances[owner][spender]),
// the input arc takes current out and the output arc puts amount in, so the
// slot ends at exactly amount.
func NewERC020(name string) *tokenmodel.Schema {
	return dsl.Build(name).
		Version("ERC-020:1.0.0").
		// States
		Data("totalSupply", "uint256").
		Data("balances", "map[address]uint256").Exported().
		Data("allowances", "map[address]map[address]uint256").Exported().
		// Actions with guards
		Action("transfer").Guard("from == caller && balances[from] >= amount && to != address(0)").
		Action("approve").Guard("owner == caller && current == allowances[owner][spender]").
		Action("transferFrom").Guard("balances[from] >= amount && allowances[from][caller] >= amount").
		Action("mint").Guard("to != address(0)").
		Action("burn").Guard("from == caller && balances[from] >= amount").
		// Transfer flows
		Flow("balances", "transfer").Keys("from").
		Flow("transfer", "balances").Keys("to").
		// Approve flows: take the old allowance out, put the new one in
		Flow("allowances", "approve").Keys("owner", "spender").Value("current").
		Flow("approve", "allowances").Keys("owner", "spender").Value("amount").
		// TransferFrom flows
		Flow("balances", "transferFrom").Keys("from").
		Flow("allowances", "transferFrom").Keys("from", "caller").
		Flow("transferFrom", "balances").Keys("to").
		// Mint flows
		Flow("mint", "balances").Keys("to").
		Flow("mint", "totalSupply").
		// Burn flows
		Flow("balances", "burn").Keys("from").
		Flow("totalSupply", "burn").
		// Invariants
		Constraint("conservation", "sum(balances) == totalSupply").
		Constraint("non_negative", "forall a: balances[a] >= 0").
		MustSchema()
}
