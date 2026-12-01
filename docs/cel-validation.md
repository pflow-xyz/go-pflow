# CEL validation: checking a firing, not running it

go-pflow's `cel` package (this repo; its own module,
`github.com/pflow-xyz/go-pflow/cel`) and pflow-rs's `pflow-cel` crate validate proposed
Petri-net firings, with guards written in [CEL](https://cel.dev), Google's
Common Expression Language. The two implement one API and are held to one
conformance file.

## Validation, not execution

A transaction is a **proposed firing**: a net, an input marking, a
transition, the transaction's bindings (its named arguments) and the output
marking it claims. A validator computes nothing on the transaction's behalf;
it only asserts. The firing is valid iff

- **(a) enabled**: the input marking enables the transition. Every normal or
  read arc from a token place finds at least its weight, no inhibitor arc
  finds its weight, and no token place ends above its capacity (capacity is
  a post-firing bound, netting out what the firing consumes; 0 is unbounded,
  as in the metamodel firing rule);
- **(b) guarded**: the transition's guard, in CEL, evaluates to `true` over
  the input marking and the bindings;
- **(c) conserved**: the proposed output marking equals the input marking
  plus the transition's incidence column, bound by the transaction.

`ValidateFiring(net, in, transition, bindings, out)` returns nil or the
first `*Violation`, whose `Kind` names the rule broken
(`insufficient_tokens`, `inhibited`, `capacity_exceeded`, `guard_false`,
`guard_error`, `guard_untranslatable`, `underflow`, `overflow`,
`marking_mismatch`, and the malformed-proposal kinds). `ProposeFiring` gives
the output a valid firing must claim: what a client builds a transaction
with, never what a validator trusts.

CEL fits this job because it is not Turing-complete: no loops, no recursion,
evaluation bounded by the expression's size, and one specification with
implementations in Go, Java, C++ and Rust. Two validators in two languages
can be made to agree, and the conformance file checks that they do. Later, a
ZK circuit compiled from the same net is a third implementation, checked
against this plain one.

## Worked example: an ERC-20 transfer

The ERC-20 the conformance vectors carry (this repo's `examples/erc`
`NewERC020` as it stood at `2a9a0e5`, before the ERC model fixes) has a data
place `balances: map[address]uint256`, an action `transfer` with the guard
`balances[from] >= amount && to != address(0)`, and two arcs:
`balances -[from]-> transfer` and `transfer -[to]-> balances`, each carrying
`amount`.

The guard in CEL, as both implementations write it:

```text
(((from in balances ? balances[from] : 0) >= amount) && (to != "0x0000000000000000000000000000000000000000"))
```

A read of a key the map does not hold yields the value type's zero, as
contract storage does, instead of CEL's "no such key" error, so the
translation needs the schema as well as the AST. `address(0)` is the zero
address string.

The proposal:

```json
{
  "transition": "transfer",
  "bindings":    {"from": "0x…a1", "to": "0x…b0", "amount": 25},
  "marking_in":  {"totalSupply": 100, "balances": {"0x…a1": 60, "0x…b0": 40}},
  "marking_out": {"totalSupply": 100, "balances": {"0x…a1": 35, "0x…b0": 65}}
}
```

(a) holds (no token places), (b) is `60 >= 25 && to != 0x0…0`, and (c): the
input arc subtracts 25 at `balances[from]`, the output arc adds 25 at
`balances[to]`, giving exactly `marking_out`. Valid. Claim `"0x…b0": 66` and
the verdict is `marking_mismatch` at `balances`; claim `"totalSupply": 101`
and it is `marking_mismatch` at `totalSupply`; ask to move 61 and it is
`guard_false`. A transfer whose amount empties a balance may write the zero
out or leave the entry absent: absent entries hold their type's zero, so
both are the same marking.

That model has no `caller == from` guard, so anyone may move anyone's tokens,
and the vectors say so (`erc20-transfer-by-stranger` is valid). A model is
the place to fix that; the validator checks the model as written. The model
has since been fixed (`examples/erc`: transfer and burn require
`from == caller`, approve sets the allowance; see `CHANGELOG.md`); the vectors
keep the old net until pflow-rs regenerates them from its corrected list.

## The initial marking is a point from the unit

`InitialMarking(net)` is a pure value, not a special first transaction. In
the monoidal category of markings, the unit `I` is the marking of no places
(`Unit()`), each place's initial value is a point `I → P` from the unit into
that place's state space (`Point(state)`: its declared initial value, or its
type's zero), and a net's initial marking is those points tensored together
(`Tensor`, defined only on disjoint places):

```text
InitialMarking(net) = Point(p1) ⊗ Point(p2) ⊗ … ⊗ Point(pn)
```

So genesis is not a special case: it is this value, and the first
transaction (`erc20-mint-genesis` in the vectors) is validated against it like
any other. Composition of nets (Baez and Master's open Petri nets) composes
initial markings the same way, place by place: a net built only by
tensoring and gluing gets its initial marking from its parts, with nothing
to special-case.

## Semantics, precisely

- **Markings.** A token place holds a non-negative integer. A data place
  holds a value of its declared type: integers (int64 for now), addresses as
  `"0x…"` strings, bools, strings, objects for structs, and for
  `map[K]V` a JSON object (integer keys as canonical decimal strings, which
  become CEL `int` keys). Absent places and entries are zero; comparison is
  on the canonical form, which drops zero entries.
- **Arcs on data places** follow the contract backends (and pflow-rs's
  `pflow_tokenmodel::Runtime`, which shares pflow-cel's firing core), not
  go-pflow's `tokenmodel.Runtime`: a numeric value is subtracted (input) or
  added (output); an address, bytes32, bool, string or struct value is
  cleared (input) or assigned (output). An arc's value is a binding or a
  literal (an integer, `true`, `false`); an arc with none carries `to` into
  an address place, `isApproved` (or `true` when unbound) into a bool place,
  and `amount` otherwise. An arc with no keys on a scalar place applies to
  the scalar (`mint → totalSupply`), where `Runtime` does nothing. A batch
  arc (`"batch": true`) applies once per element of its array bindings.
  Inputs apply before outputs, each in arc order, and an unsigned place that
  would go below zero is `underflow`.
- **Access** (`"access": "onlyOwner"` or `"onlyRole(R)"` on an action) is
  checked after enablement and before the guard, as its own CEL conjunct
  (`ActionAccessCEL`; `access_cel` in the vectors): `caller == owner`, or
  `roles[R][caller]` with zero-default reads. A caller who fails it is
  `unauthorized`. In guards, `hasRole(r, a)` is `roles[r][a]`,
  `getRoleAdmin(r)` is `roleAdmin[r]`, and a declared role's name is its
  bytes32 id as a string literal (`cel/acl.go`).
- **Declared bindings** (an action's `bindings`: `now`, `maxWithdraw`,
  `signatureValid`, `receiverAccepted`, …) are values the transaction
  carries from outside the net: a missing one is `missing_binding`, one of
  the wrong type `malformed_bindings`. The validator checks the firing
  against the value; it cannot recompute it.
- **Struct types** (a schema's `types`) have a zero value: a missing key
  reads as `{"total": 0, "start": 0, …}` (every field, in declaration
  order), and a stored struct missing a field reads that field's zero.
- **Capacity** is a token state's `capacity` (a `Net`'s `Capacity` map
  still works and wins).
- **Guards** translate operator for operator, fully parenthesized. `len` is
  CEL's `size`. A float literal, a function CEL has not got (`sum`, or
  contract code such as ERC-5725's `vestedAmount`), or a CEL reserved word is
  `guard_untranslatable`: a validator cannot call contract code. An
  evaluation error (an unbound name, `/ 0`, int64 overflow) is `guard_error`.
  CEL's `&&` and `||` absorb errors (`false && error` is `false`), and the
  vectors pin that.
- **Bindings** may not share a name with a place (`binding_shadows_state`):
  a guard identifier must mean one thing.

## Conformance

`cel/testdata/conformance.json` here and
`crates/pflow-cel/testdata/conformance.json` in pflow-rs are the same bytes; each repo's
test suite pins its sha256, so a change in one fails both until the copies
and both pins agree. Version 2 holds the nets (pflow-rs's frozen
`erc::all()` schemas, its canonical standards `pflow/*` from
`standards::all()`, a token net with weights, a read arc, an inhibitor and
capacities, and a data net with arithmetic, comparison, string and bool
guards), the CEL text of every guard and access conjunct (which both
implementations must write byte for byte), every net's initial marking, and
415 proposed firings, each naming its transition's element id
(`transition_id`): the 74 hand-written ones of version 1 (one,
`erc721-go-pflow-mint`, now valid under the value-less-arc rule) and the
standards' vectors, generated in pflow-rs from seeded walks (owner, member
and stranger callers for every access-guarded action, missing and adverse
declared bindings, tampered outputs, int64 boundary cases). See pflow-rs
`docs/standards.md`.

Version 6 (the net is the oracle) keeps all of that unchanged and adds three
sections: `traces` (166 paths from each net's genesis marking through its
bounded reachability graph, 1,484 steps, each step the verdict the net's firing
rule gives from the marking the steps before it left, valid steps carrying the
whole marking after), `invariants` (the net's P-invariants, derived from its
arcs: `sum` of every numeric leaf of a place, or `count` of the non-zero
entries of an address register) and `trace_bounds` (the domains and bounds the
graphs were explored with). `TestConformanceTraces` replays every trace through
`ProposeFiring` / `ValidateFiring` from the carried marking, refused steps
included (a step marked `not_a_call` is still run: the validator is not a
contract call); `TestConformanceInvariants` asserts every invariant at genesis
and after every step, on the markings this package proposes. The design is
pflow-rs `docs/conformance-v6.md`.

The file is generated in pflow-rs (`make cel-vectors`, from
`crates/pflow-cel/examples/gen_conformance.rs`, whose ERC nets are its
`erc::all()`, held to the JSON this repo's schemas marshal) and copied here;
there, `make verify` regenerates it
and fails on any difference. Here, `make verify` runs the `cel` module's vet
and tests, the vectors among them, and compares pflow-rs's copy when that
repo is checked out beside this one (`PFLOW_RS=../pflow-rs`), then
`bazel test //cel/...` when Bazel is on PATH. Under Bazel each net of the
vectors is its own target, `//cel:conformance_<net>` (e.g.
`//cel:conformance_pflow_ERC20`), on its own slice of the file, so a change to
one net's vectors re-runs one target ([bazel.md](bazel.md)).

Libraries: [cel-go](https://github.com/google/cel-go) (module
`cel.dev/cel-go` v0.33, Apache-2.0) here, where `cel` is its own Go module so
cel-go and protobuf stay out of go-pflow's core module dependencies (Bazel
reads both go.mod files through `go.bazel.work`);
[cel-rust](https://github.com/cel-rust/cel-rust) (crate `cel` 0.16, MIT) in
pflow-rs, where `pflow-cel` is behind the umbrella crate's `cel` feature.

## Limits and open questions

- Integers are int64; uint256 balances beyond 2^63 need a big-integer CEL
  value (cel-go has none built in either).
- Default-on-missing reads repeat the map expression
  (`operators[owners[tokenId]][caller]` grows quickly). cel-go's optional
  syntax (`m[?k].orValue(0)`) is shorter but cel-rust lacks it.
- Address strings are compared as written; nothing normalizes case.
- An undeclared struct type (bitwrap's `VestingSchedule` in the frozen ERC
  schemas) still has no known zero; the canonical standards declare theirs.
- `cel/go.mod` requires go-pflow through `replace github.com/pflow-xyz/go-pflow => ../`.
  Before the module is tagged (`cel/v0.1.0`), that replace has to become a
  require of a released go-pflow version.
