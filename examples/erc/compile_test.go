package main

import (
	"testing"

	"github.com/pflow-xyz/go-pflow/codegen/solidity"
	"github.com/pflow-xyz/go-pflow/codegen/solidity/solctest"
	"github.com/pflow-xyz/go-pflow/tokenmodel"
)

// TestExamplesCompile compiles every contract this example generates with
// solc (skipped without one; required in CI, see solctest).
func TestExamplesCompile(t *testing.T) {
	for name, build := range map[string]func(string) *tokenmodel.Schema{
		"ERC20Token":   NewERC020,
		"ERC721Token":  NewERC721,
		"ERC1155Token": NewERC1155,
	} {
		t.Run(name, func(t *testing.T) {
			solctest.Compile(t, name, solidity.Generate(build(name)))
		})
	}
}
