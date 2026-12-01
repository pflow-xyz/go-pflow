package solidity

import (
	"strings"
	"testing"

	"github.com/pflow-xyz/go-pflow/codegen/solidity/solctest"
	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/dsl"
)

func TestGenerateERC020(t *testing.T) {
	schema := dsl.Build("TestToken").
		Version("ERC-020:1.0.0").
		Data("balances", "map[address]uint256").Exported().
		Data("allowances", "map[address]map[address]uint256").Exported().
		Data("totalSupply", "uint256").Exported().
		Action("transfer").Guard("balances[from] >= amount && to != address(0)").
		Action("approve").
		Action("transferFrom").Guard("balances[from] >= amount && allowances[from][caller] >= amount && to != address(0)").
		Action("mint").
		Action("burn").Guard("balances[from] >= amount").
		Flow("balances", "transfer").Keys("from").
		Flow("transfer", "balances").Keys("to").
		Flow("allowances", "approve").Keys("owner", "spender").
		Flow("approve", "allowances").Keys("owner", "spender").
		Flow("balances", "transferFrom").Keys("from").
		Flow("transferFrom", "balances").Keys("to").
		Flow("allowances", "transferFrom").Keys("from", "caller").
		Flow("mint", "balances").Keys("to").
		Flow("mint", "totalSupply").
		Flow("balances", "burn").Keys("from").
		Flow("totalSupply", "burn").
		Constraint("conservation", "sum(balances) == totalSupply").
		MustSchema()

	sol := Generate(schema)

	// Verify contract structure
	if !strings.Contains(sol, "contract TestToken") {
		t.Error("expected contract declaration")
	}

	// Verify state variables
	if !strings.Contains(sol, "mapping(address => uint256) public balances") {
		t.Error("expected balances mapping")
	}

	if !strings.Contains(sol, "mapping(address => mapping(address => uint256)) public allowances") {
		t.Error("expected allowances mapping")
	}

	// Verify functions
	if !strings.Contains(sol, "function transfer(") {
		t.Error("expected transfer function")
	}

	if !strings.Contains(sol, "function approve(") {
		t.Error("expected approve function")
	}

	// Verify guards translated to require
	if !strings.Contains(sol, "require(balances[from] >= amount") {
		t.Error("expected balance check require")
	}

	if !strings.Contains(sol, "require(to != address(0)") {
		t.Error("expected zero address check")
	}

	// Verify events
	if !strings.Contains(sol, "event Transfer(") {
		t.Error("expected Transfer event")
	}

	// Verify view functions
	if !strings.Contains(sol, "function balanceOf(address account)") {
		t.Error("expected balanceOf view function")
	}

	t.Logf("Generated %d bytes of Solidity", len(sol))
}

func TestTypeConversion(t *testing.T) {
	tests := []struct {
		arcType string
		solType string
	}{
		{"uint256", "uint256"},
		{"map[address]uint256", "mapping(address => uint256)"},
		{"map[address]map[address]uint256", "mapping(address => mapping(address => uint256))"},
		{"map[uint256]address", "mapping(uint256 => address)"},
		{"map[address]map[address]bool", "mapping(address => mapping(address => bool))"},
		{"map[uint256]map[address]uint256", "mapping(uint256 => mapping(address => uint256))"},
	}

	for _, tc := range tests {
		got := toSolidityType(tc.arcType)
		if got != tc.solType {
			t.Errorf("toSolidityType(%q) = %q, want %q", tc.arcType, got, tc.solType)
		}
	}
}

func TestGuardTranslation(t *testing.T) {
	tests := []struct {
		guard   string
		contain string
	}{
		{"balances[from] >= amount", "require(balances[from] >= amount"},
		{"to != address(0)", "require(to != address(0)"},
		{"caller == from || operators[from][caller]", "msg.sender"},
	}

	for _, tc := range tests {
		requires := translateGuard(tc.guard)
		joined := strings.Join(requires, " ")
		if !strings.Contains(joined, tc.contain) {
			t.Errorf("translateGuard(%q) should contain %q, got %v", tc.guard, tc.contain, requires)
		}
	}
}

func TestGenerateSimpleSchema(t *testing.T) {
	schema := dsl.Build("Counter").
		Version("1.0.0").
		Token("count").Initial(100).Exported().
		Action("increment").
		Action("decrement").Guard("count > 0").
		Flow("increment", "count").
		Flow("count", "decrement").
		MustSchema()

	sol := Generate(schema)

	if !strings.Contains(sol, "contract Counter") {
		t.Error("expected contract Counter")
	}

	if !strings.Contains(sol, "uint256 public count") {
		t.Error("expected count state variable")
	}

	if !strings.Contains(sol, "function increment(") {
		t.Error("expected increment function")
	}

	if !strings.Contains(sol, "function decrement(") {
		t.Error("expected decrement function")
	}

	if !strings.Contains(sol, "require(count > 0") {
		t.Error("expected guard require statement")
	}

	t.Logf("Generated Counter contract:\n%s", sol)
}

// TestGeneratedSchemasCompile compiles this file's schemas with solc. A
// schema without vesting state used to emit currentEpoch without declaring it.
func TestGeneratedSchemasCompile(t *testing.T) {
	for _, s := range []*tokenmodel.Schema{
		dsl.Build("TestToken").
			Version("ERC-020:1.0.0").
			Data("balances", "map[address]uint256").Exported().
			Data("allowances", "map[address]map[address]uint256").Exported().
			Data("totalSupply", "uint256").Exported().
			Action("transfer").Guard("balances[from] >= amount && to != address(0)").
			Action("approve").
			Action("transferFrom").Guard("balances[from] >= amount && allowances[from][caller] >= amount && to != address(0)").
			Action("mint").
			Action("burn").Guard("balances[from] >= amount").
			Flow("balances", "transfer").Keys("from").
			Flow("transfer", "balances").Keys("to").
			Flow("allowances", "approve").Keys("owner", "spender").
			Flow("approve", "allowances").Keys("owner", "spender").
			Flow("balances", "transferFrom").Keys("from").
			Flow("transferFrom", "balances").Keys("to").
			Flow("allowances", "transferFrom").Keys("from", "caller").
			Flow("mint", "balances").Keys("to").
			Flow("mint", "totalSupply").
			Flow("balances", "burn").Keys("from").
			Flow("totalSupply", "burn").
			Constraint("conservation", "sum(balances) == totalSupply").
			MustSchema(),
		dsl.Build("Counter").
			Version("1.0.0").
			Token("count").Initial(100).Exported().
			Action("increment").
			Action("decrement").Guard("count > 0").
			Flow("increment", "count").
			Flow("count", "decrement").
			MustSchema(),
	} {
		t.Run(s.Name, func(t *testing.T) {
			sol := Generate(s)
			if !strings.Contains(sol, "uint256 public currentEpoch;") {
				t.Error("events emit currentEpoch, so it must be declared")
			}
			solctest.Compile(t, s.Name, sol)
		})
	}
}

// TestGenerateExplicitArcValues covers the arcs an ERC-721 needs: a literal
// value ("1") is an amount, not a parameter; an address or bool value is
// assigned; an input arc on an address map clears the slot; a guard's
// reference to a state reads storage and is never a parameter; and a scalar
// owner state starts at the deployer.
func TestGenerateExplicitArcValues(t *testing.T) {
	schema := dsl.Build("NFT").
		Version("ERC-721:1.0.0").
		Data("owner", "address").
		Data("owners", "map[uint256]address").Exported().
		Data("operators", "map[address]map[address]bool").
		Data("balances", "map[address]uint256").
		Action("transferFrom").Guard("owners[tokenId] == from && caller == from").
		Action("setApprovalForAll").Guard("operator != address(0)").
		Action("mint").Guard("caller == owner").
		Flow("owners", "transferFrom").Keys("tokenId").
		Flow("balances", "transferFrom").Keys("from").Value("1").
		Flow("transferFrom", "owners").Keys("tokenId").Value("to").
		Flow("transferFrom", "balances").Keys("to").Value("1").
		Flow("setApprovalForAll", "operators").Keys("caller", "operator").Value("isApproved").
		Flow("mint", "owners").Keys("tokenId").Value("to").
		Flow("mint", "balances").Keys("to").Value("1").
		MustSchema()

	sol := Generate(schema)
	for _, want := range []string{
		"function transferFrom(address from, address to, uint256 tokenId) external {",
		"delete owners[tokenId];",
		"balances[from] -= 1;",
		"owners[tokenId] = to;",
		"balances[to] += 1;",
		"function setApprovalForAll(address operator, bool isApproved) external {",
		"operators[msg.sender][operator] = isApproved;",
		"function mint(address to, uint256 tokenId) external onlyOwner {",
		"require(msg.sender == owner",
		"        owner = msg.sender;\n",
	} {
		if !strings.Contains(sol, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"uint256 1", ", 1)", "uint256 owners", "address owner,", "uint256 isApproved"} {
		if strings.Contains(sol, bad) {
			t.Errorf("unexpected %q", bad)
		}
	}
}
