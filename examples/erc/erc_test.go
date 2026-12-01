package main

import (
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/pflow-xyz/go-pflow/tokenmodel"
	"github.com/pflow-xyz/go-pflow/tokenmodel/guard"
)

// These tests run the ERC schemas the way a contract backend does (the
// semantics docs/cel-validation.md writes down and pflow-rs's contract
// backends generate): a guard that is false reverts; an arc on a numeric slot
// subtracts (input) or adds (output) its value, and a slot that would go below
// zero reverts; an arc on an address or bool slot clears it (input) or assigns
// its value (output); inputs apply before outputs, each in arc order. An arc's
// value is a binding, an integer literal ("1"), or the default binding amount.
//
// Storage is dense over a small universe of addresses and token ids, so every
// read in a guard finds its type's zero rather than a missing key.

const zeroAddr = "0x0000000000000000000000000000000000000000"

var (
	alice = addr(0xa1)
	bob   = addr(0xb0)
	carol = addr(0xc0)
	dave  = addr(0xd0)
	// The universe a walk draws from. The zero address is in it so that the
	// zero-address guards get exercised.
	addrs    = []string{zeroAddr, alice, bob, carol, dave}
	tokenIDs = []string{"1", "2", "3"}
)

func addr(n int) string { return fmt.Sprintf("0x%040x", n) }

// machine is a schema plus its storage.
type machine struct {
	s     *tokenmodel.Schema
	state map[string]any
}

func newMachine(t *testing.T, s *tokenmodel.Schema) *machine {
	t.Helper()
	m := &machine{s: s, state: map[string]any{}}
	for _, st := range s.States {
		m.state[st.ID] = zeroOf(t, st.Type)
	}
	return m
}

// zeroOf builds the dense zero value of a declared type.
func zeroOf(t *testing.T, typ string) any {
	t.Helper()
	if strings.HasPrefix(typ, "map[") {
		end := strings.Index(typ, "]")
		key, elem := typ[4:end], typ[end+1:]
		keys := addrs
		if key != "address" {
			keys = tokenIDs
		}
		m := make(map[string]any, len(keys))
		for _, k := range keys {
			m[k] = zeroOf(t, elem)
		}
		return m
	}
	switch typ {
	case "uint256":
		return int64(0)
	case "address":
		return zeroAddr
	case "bool":
		return false
	}
	t.Fatalf("no zero for type %q", typ)
	return nil
}

func leafType(typ string) string {
	for strings.HasPrefix(typ, "map[") {
		typ = typ[strings.Index(typ, "]")+1:]
	}
	return typ
}

func deepCopy(v any) any {
	if m, ok := v.(map[string]any); ok {
		c := make(map[string]any, len(m))
		for k, x := range m {
			c[k] = deepCopy(x)
		}
		return c
	}
	return v
}

// fire runs an action with bindings. It returns false, leaving storage as it
// was, when the action reverts (its guard is false, or a slot would go below
// zero).
func (m *machine) fire(t *testing.T, action string, b map[string]any) bool {
	t.Helper()
	a := m.s.ActionByID(action)
	if a == nil {
		t.Fatalf("no action %q", action)
	}
	for name := range b {
		if m.s.StateByID(name) != nil {
			t.Fatalf("binding %q shadows a state", name)
		}
	}
	env := make(map[string]any, len(m.state)+len(b))
	for k, v := range m.state {
		env[k] = v
	}
	for k, v := range b {
		env[k] = v
	}
	ok, err := guard.Evaluate(a.Guard, env, nil)
	if err != nil {
		t.Fatalf("%s guard %q: %v", action, a.Guard, err)
	}
	if !ok {
		return false
	}

	next := deepCopy(m.state).(map[string]any)
	for _, output := range []bool{false, true} {
		for _, arc := range m.s.Arcs {
			id := arc.Source
			if output {
				id = arc.Target
			}
			if (output && arc.Source != action) || (!output && arc.Target != action) {
				continue
			}
			if !applyArc(t, next, m.s.StateByID(id), arc, b, output) {
				return false
			}
		}
	}
	m.state = next
	return true
}

func applyArc(t *testing.T, storage map[string]any, st *tokenmodel.State, arc tokenmodel.Arc, b map[string]any, output bool) bool {
	t.Helper()
	parent, key := storage, st.ID
	for i, k := range arc.Keys {
		kv, ok := b[k]
		if !ok {
			t.Fatalf("arc %s->%s: key %q unbound", arc.Source, arc.Target, k)
		}
		if i > 0 {
			parent = parent[key].(map[string]any)
		} else {
			parent = storage[st.ID].(map[string]any)
		}
		key = fmt.Sprint(kv)
		if _, ok := parent[key]; !ok {
			t.Fatalf("arc %s->%s: key %q=%v outside the universe", arc.Source, arc.Target, k, kv)
		}
	}
	vname := arc.Value
	if vname == "" {
		vname = "amount"
	}
	switch leaf := leafType(st.Type); leaf {
	case "uint256":
		n, err := strconv.ParseInt(vname, 10, 64)
		if err != nil {
			v, ok := b[vname].(int64)
			if !ok {
				t.Fatalf("arc %s->%s: value %q is not a bound integer", arc.Source, arc.Target, vname)
			}
			n = v
		}
		cur := parent[key].(int64)
		if output {
			parent[key] = cur + n
		} else if cur < n {
			return false // underflow reverts
		} else {
			parent[key] = cur - n
		}
	default: // address, bool
		if !output {
			parent[key] = zeroOf(t, leaf)
			return true
		}
		v, ok := b[vname]
		if !ok {
			t.Fatalf("arc %s->%s: value %q unbound", arc.Source, arc.Target, vname)
		}
		// The value must have the slot's type: an arc that writes a uint
		// into an address or bool map is a broken model, not a revert.
		if _, isStr := v.(string); leaf == "address" && !isStr {
			t.Fatalf("arc %s->%s writes %s=%v (%T) into an address slot of %s", arc.Source, arc.Target, vname, v, v, st.ID)
		}
		if _, isBool := v.(bool); leaf == "bool" && !isBool {
			t.Fatalf("arc %s->%s writes %s=%v (%T) into a bool slot of %s", arc.Source, arc.Target, vname, v, v, st.ID)
		}
		parent[key] = v
	}
	return true
}

func (m *machine) uintMap(id string) map[string]any { return m.state[id].(map[string]any) }

// checkConstraints evaluates every constraint the schema declares, by its ID.
// A constraint this test does not know fails, so a new one gets a checker.
func (m *machine) checkConstraints(t *testing.T) error {
	t.Helper()
	for _, c := range m.s.Constraints {
		var err error
		switch c.ID {
		case "conservation":
			err = m.conservation()
		case "non_negative":
			for a, v := range m.uintMap("balances") {
				if v.(int64) < 0 {
					err = fmt.Errorf("balances[%s] = %d", a, v)
				}
			}
		case "ownership":
			bal := m.uintMap("balances")
			for tok, o := range m.uintMap("owners") {
				if o != zeroAddr && bal[o.(string)].(int64) < 1 {
					err = fmt.Errorf("owners[%s] = %s but balances[%s] = %d", tok, o, o, bal[o.(string)])
				}
			}
		default:
			t.Fatalf("no checker for constraint %q (%s)", c.ID, c.Expr)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", c.ID, err)
		}
	}
	return nil
}

func (m *machine) conservation() error {
	if m.s.StateByID("tokenSupply") != nil { // ERC-1155: per token id
		supply := m.uintMap("tokenSupply")
		for _, tok := range tokenIDs {
			var sum int64
			for _, v := range m.uintMap("balances")[tok].(map[string]any) {
				sum += v.(int64)
			}
			if sum != supply[tok].(int64) {
				return fmt.Errorf("sum(balances[%s]) = %d, tokenSupply[%s] = %d", tok, sum, tok, supply[tok])
			}
		}
		return nil
	}
	var sum int64
	for _, v := range m.uintMap("balances") {
		sum += v.(int64)
	}
	if total := m.state["totalSupply"].(int64); sum != total {
		return fmt.Errorf("sum(balances) = %d, totalSupply = %d", sum, total)
	}
	return nil
}

// exactOwnership is stronger than the ownership constraint: every address's
// balance is the number of tokens it owns.
func (m *machine) exactOwnership() error {
	count := map[string]int64{}
	for _, o := range m.uintMap("owners") {
		if o != zeroAddr {
			count[o.(string)]++
		}
	}
	for a, v := range m.uintMap("balances") {
		if a != zeroAddr && v.(int64) != count[a] {
			return fmt.Errorf("balances[%s] = %d, owns %d", a, v, count[a])
		}
	}
	return nil
}

// bindingNames is every name an action reads that is not a state: guard
// identifiers, arc keys and non-literal arc values (plus amount, the default).
func bindingNames(t *testing.T, s *tokenmodel.Schema, action string) []string {
	t.Helper()
	names := map[string]bool{}
	if g := s.ActionByID(action).Guard; g != "" {
		c, err := guard.Compile(g)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range c.Identifiers() {
			names[id] = true
		}
	}
	for _, arc := range s.Arcs {
		if arc.Source != action && arc.Target != action {
			continue
		}
		for _, k := range arc.Keys {
			names[k] = true
		}
		v := arc.Value
		if v == "" {
			v = "amount"
		}
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			names[v] = true
		}
	}
	var out []string
	for n := range names {
		if s.StateByID(n) == nil {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// randomBindings draws bindings for an action. It leans towards bindings
// that can succeed (from is often the caller or the token's owner, current is
// often the stored allowance) so the walk gets somewhere, but every
// parameter is also drawn freely, strangers and the zero address included.
func (m *machine) randomBindings(t *testing.T, r *rand.Rand, action string) map[string]any {
	b := map[string]any{}
	pick := func(xs []string) string { return xs[r.Intn(len(xs))] }
	for _, n := range bindingNames(t, m.s, action) {
		switch n {
		case "amount", "current":
			b[n] = int64(r.Intn(5))
		case "tokenId":
			b[n] = pick(tokenIDs)
		case "isApproved":
			b[n] = r.Intn(2) == 0
		default: // addresses
			b[n] = pick(addrs)
		}
	}
	// Every transaction has a sender, never address(0), whether or not the
	// action reads it.
	b["caller"] = pick(addrs[1:])
	if r.Intn(2) == 0 {
		if _, ok := b["from"]; ok {
			b["from"] = b["caller"]
		}
		if _, ok := b["owner"]; ok && m.s.StateByID("owner") == nil {
			b["owner"] = b["caller"]
		}
	}
	if tok, ok := b["tokenId"].(string); ok && r.Intn(2) == 0 {
		if owners, ok := m.state["owners"].(map[string]any); ok {
			b["from"] = owners[tok]
			if r.Intn(2) == 0 {
				b["caller"] = owners[tok]
			}
		}
	}
	if _, ok := b["current"]; ok && r.Intn(4) != 0 {
		if o, s := b["owner"].(string), b["spender"].(string); o != "" && s != "" {
			b["current"] = m.uintMap("allowances")[o].(map[string]any)[s]
		}
	}
	return b
}

var schemas = []struct {
	name string
	new  func(string) *tokenmodel.Schema
}{
	{"ERC20Token", NewERC020},
	{"ERC721Token", NewERC721},
	{"ERC1155Token", NewERC1155},
}

// TestConstraintsHoldOnRandomWalk fires random actions with random bindings
// and checks every declared constraint (conservation, non_negative,
// ownership) after each firing that does not revert.
func TestConstraintsHoldOnRandomWalk(t *testing.T) {
	const steps = 4000
	for _, sc := range schemas {
		for seed := int64(1); seed <= 5; seed++ {
			t.Run(fmt.Sprintf("%s/seed%d", sc.name, seed), func(t *testing.T) {
				s := sc.new(sc.name)
				m := newMachine(t, s)
				if s.StateByID("owner") != nil {
					m.state["owner"] = alice // genesis: the deployer administers
				}
				r := rand.New(rand.NewSource(seed))
				fired := map[string]int{}
				for i := 0; i < steps; i++ {
					a := s.Actions[r.Intn(len(s.Actions))].ID
					b := m.randomBindings(t, r, a)
					if !m.fire(t, a, b) {
						continue
					}
					fired[a]++
					if err := m.checkConstraints(t); err != nil {
						t.Fatalf("step %d: %s %v broke %v", i, a, b, err)
					}
					if s.StateByID("owners") != nil {
						if err := m.exactOwnership(); err != nil {
							t.Fatalf("step %d: %s %v: %v", i, a, b, err)
						}
					}
				}
				for _, a := range s.Actions {
					if fired[a.ID] == 0 {
						t.Errorf("action %s never fired in %d steps", a.ID, steps)
					}
				}
			})
		}
	}
}

func TestERC20StrangerCannotMoveTokens(t *testing.T) {
	m := newMachine(t, NewERC020("T"))
	if !m.fire(t, "mint", map[string]any{"to": alice, "amount": int64(10), "caller": alice}) {
		t.Fatal("mint refused")
	}
	if m.fire(t, "transfer", map[string]any{"caller": bob, "from": alice, "to": bob, "amount": int64(3)}) {
		t.Fatal("a stranger moved alice's tokens with transfer")
	}
	if m.fire(t, "burn", map[string]any{"caller": bob, "from": alice, "amount": int64(3)}) {
		t.Fatal("a stranger burned alice's tokens")
	}
	if !m.fire(t, "transfer", map[string]any{"caller": alice, "from": alice, "to": bob, "amount": int64(3)}) {
		t.Fatal("alice could not transfer her own tokens")
	}
	if !m.fire(t, "burn", map[string]any{"caller": alice, "from": alice, "amount": int64(2)}) {
		t.Fatal("alice could not burn her own tokens")
	}
	bal := m.uintMap("balances")
	if bal[alice] != int64(5) || bal[bob] != int64(3) || m.state["totalSupply"] != int64(8) {
		t.Fatalf("balances %v, supply %v", bal, m.state["totalSupply"])
	}
}

func TestERC20ApproveSetsNotAdds(t *testing.T) {
	m := newMachine(t, NewERC020("T"))
	allowance := func() any { return m.uintMap("allowances")[alice].(map[string]any)[bob] }
	approve := func(caller string, amount, current int64) bool {
		return m.fire(t, "approve", map[string]any{"caller": caller, "owner": alice, "spender": bob, "amount": amount, "current": current})
	}
	if !approve(alice, 5, 0) || allowance() != int64(5) {
		t.Fatalf("first approve: allowance %v", allowance())
	}
	if !approve(alice, 3, 5) || allowance() != int64(3) {
		t.Fatalf("second approve must set 3, not add to 8: allowance %v", allowance())
	}
	if approve(alice, 7, 0) {
		t.Fatal("approve with a stale current must revert")
	}
	if approve(carol, 9, 3) {
		t.Fatal("a stranger set alice's allowance")
	}
	if allowance() != int64(3) {
		t.Fatalf("allowance %v after refused approvals", allowance())
	}
}

func TestERC721StrangerCannotMoveOrBurn(t *testing.T) {
	m := newMachine(t, NewERC721("N"))
	if !m.fire(t, "mint", map[string]any{"to": alice, "tokenId": "1", "caller": alice}) {
		t.Fatal("mint refused")
	}
	if got := m.uintMap("balances")[alice]; got != int64(1) {
		t.Fatalf("mint must add exactly 1 to the balance, got %v", got)
	}
	if m.fire(t, "transferFrom", map[string]any{"caller": bob, "from": alice, "to": bob, "tokenId": "1"}) {
		t.Fatal("a stranger transferred alice's token")
	}
	if m.fire(t, "burn", map[string]any{"caller": bob, "from": alice, "tokenId": "1"}) {
		t.Fatal("a stranger burned alice's token")
	}
	if m.fire(t, "burn", map[string]any{"caller": alice, "from": bob, "tokenId": "1"}) {
		t.Fatal("burn charged the balance of an address that does not own the token")
	}
	if m.fire(t, "approve", map[string]any{"caller": alice, "to": alice, "tokenId": "1"}) {
		t.Fatal("approve to the current owner must revert")
	}
	if !m.fire(t, "approve", map[string]any{"caller": alice, "to": bob, "tokenId": "1"}) {
		t.Fatal("owner could not approve")
	}
	if !m.fire(t, "transferFrom", map[string]any{"caller": bob, "from": alice, "to": carol, "tokenId": "1"}) {
		t.Fatal("approved address could not transfer")
	}
	if got := m.uintMap("approved")["1"]; got != zeroAddr {
		t.Fatalf("transfer must clear the approval, got %v", got)
	}
	if err := m.exactOwnership(); err != nil {
		t.Fatal(err)
	}
	if !m.fire(t, "burn", map[string]any{"caller": carol, "from": carol, "tokenId": "1"}) {
		t.Fatal("owner could not burn")
	}
	if got := m.uintMap("owners")["1"]; got != zeroAddr {
		t.Fatalf("burn must clear the owner, got %v", got)
	}
}

func TestERC721SetApprovalForAll(t *testing.T) {
	m := newMachine(t, NewERC721("N"))
	if m.fire(t, "setApprovalForAll", map[string]any{"caller": alice, "operator": zeroAddr, "isApproved": true}) {
		t.Fatal("approving address(0) as operator must revert")
	}
	if !m.fire(t, "setApprovalForAll", map[string]any{"caller": alice, "operator": bob, "isApproved": true}) {
		t.Fatal("setApprovalForAll refused")
	}
	ops := m.uintMap("operators")
	if ops[alice].(map[string]any)[bob] != true {
		t.Fatal("operator must be recorded under the caller")
	}
	for _, o := range addrs {
		for _, op := range addrs {
			if (o != alice || op != bob) && ops[o].(map[string]any)[op] != false {
				t.Fatalf("operators[%s][%s] set", o, op)
			}
		}
	}
}

func TestERC1155MintIsOwnerOnly(t *testing.T) {
	m := newMachine(t, NewERC1155("M"))
	m.state["owner"] = alice
	if m.fire(t, "mint", map[string]any{"caller": bob, "to": bob, "tokenId": "1", "amount": int64(5)}) {
		t.Fatal("a stranger minted")
	}
	if !m.fire(t, "mint", map[string]any{"caller": alice, "to": bob, "tokenId": "1", "amount": int64(5)}) {
		t.Fatal("the owner could not mint")
	}
	if !m.fire(t, "setApprovalForAll", map[string]any{"caller": bob, "operator": carol, "isApproved": true}) {
		t.Fatal("setApprovalForAll refused")
	}
	if m.uintMap("operators")[bob].(map[string]any)[carol] != true {
		t.Fatal("operator must be recorded under the caller")
	}
	if m.fire(t, "burn", map[string]any{"caller": dave, "from": bob, "tokenId": "1", "amount": int64(1)}) {
		t.Fatal("a stranger burned")
	}
	if !m.fire(t, "burn", map[string]any{"caller": carol, "from": bob, "tokenId": "1", "amount": int64(1)}) {
		t.Fatal("an operator could not burn")
	}
}
