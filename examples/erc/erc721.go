package main

import (
	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/dsl"
)

// NewERC721 creates an ERC-721 non-fungible token schema.
//
// States:
//   - owners: map of tokenId → owner address
//   - approved: map of tokenId → approved address
//   - operators: map of owner → operator → bool
//   - balances: map of address → token count
//
// Actions:
//   - transferFrom: transfer token ownership
//   - approve: approve single token transfer
//   - setApprovalForAll: approve operator for all of the caller's tokens
//   - mint: create new token
//   - burn: destroy token
//
// Every arc names the value it moves: a token is one unit of balance (=1),
// ownership is an address (=to), an operator flag is a bool (=isApproved).
// An input arc on an address or bool map clears the slot. Without the
// explicit values the arcs would move the default binding amount, and the
// ownership constraint below would not hold.
func NewERC721(name string) *tokenmodel.Schema {
	return dsl.Build(name).
		Version("ERC-721:1.0.0").
		// States
		Data("owners", "map[uint256]address").Exported().
		Data("approved", "map[uint256]address").
		Data("operators", "map[address]map[address]bool").
		Data("balances", "map[address]uint256").
		// Actions with guards
		Action("transferFrom").Guard("owners[tokenId] == from && to != address(0) && (caller == from || approved[tokenId] == caller || operators[from][caller])").
		Action("approve").Guard("(owners[tokenId] == caller || operators[owners[tokenId]][caller]) && to != owners[tokenId]").
		Action("setApprovalForAll").Guard("operator != address(0)").
		Action("mint").Guard("owners[tokenId] == address(0) && to != address(0)").
		Action("burn").Guard("owners[tokenId] == from && (owners[tokenId] == caller || approved[tokenId] == caller || operators[owners[tokenId]][caller])").
		// TransferFrom flows
		Flow("owners", "transferFrom").Keys("tokenId").
		Flow("approved", "transferFrom").Keys("tokenId"). // clears approval
		Flow("balances", "transferFrom").Keys("from").Value("1").
		Flow("transferFrom", "owners").Keys("tokenId").Value("to").
		Flow("transferFrom", "balances").Keys("to").Value("1").
		// Approve flows
		Flow("approve", "approved").Keys("tokenId").Value("to").
		// SetApprovalForAll flows: the owner is the caller, never a parameter
		Flow("setApprovalForAll", "operators").Keys("caller", "operator").Value("isApproved").
		// Mint flows
		Flow("mint", "owners").Keys("tokenId").Value("to").
		Flow("mint", "balances").Keys("to").Value("1").
		// Burn flows
		Flow("owners", "burn").Keys("tokenId").
		Flow("approved", "burn").Keys("tokenId"). // clears approval
		Flow("balances", "burn").Keys("from").Value("1").
		// Invariants
		Constraint("ownership", "forall t: owners[t] != address(0) => balances[owners[t]] >= 1").
		MustSchema()
}
