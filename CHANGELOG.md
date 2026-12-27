# Changelog

Format loosely follows [Keep a Changelog](https://keepachangelog.com/); this
project versions with `vMAJOR.MINOR.PATCH` tags and bumps minor (not patch)
for a behavior change comparable in scope to this one — e.g. `v0.28.0` for
stage-expansion and schedules landing in the engine.

## v0.37.0

Two new packages (`rewrite`, `lineage`), a new module beside this one (`cel`,
not tagged), and these changes to what existing callers get:

- `parser.FromJSON` and `ModelFromJSON` refuse a net with a guard; they used to
  drop the guard.
- `petri` reads a lone arc weight of 0 as 1, as `metamodel` already did.
- `composite.SealNet` gives a new CID to a net with a `null` before a value in a
  list, and to no other.
- `verify` answers `proved` for `bounded` on some nets where it answered
  `unknown`.
- `codegen/solidity` writes different source, and the `examples/erc` schemas
  have different CIDs.
- On arm64 only, some portable SSA and SDE runs change in the last digit, to
  what amd64, Rust and JavaScript already gave.

- **`parser`: a guarded net is refused.** `FromJSON` and `ModelFromJSON` return
  an error naming each transition whose `guard` is not empty. They used to drop
  the guard, so the net fired as if it were unguarded. An empty or absent guard
  loads as before.
- **`petri`: a lone weight of 0 reads as 1 everywhere.** `Arc.GetWeightSum`
  returns 1 for a weight of `0` or `[0]`, as `metamodel`'s firing rule already
  did, so the reachability graph, the ODE solvers, `learn`, `actor` and the
  other callers now agree with it; `validation` no longer reports such an arc.
  In a multi-color net nothing changes: a 0 component means the color is not
  involved. pflow.xyz's editor makes the same change; the `fires` vectors in
  `parser/testdata/net-schema/cases.json` are replayed in JS, Go and Rust.

- **`rewrite`: read and inhibitor arcs out, ordinary arcs in, each rewrite
  checked.** `ReadToLoop` turns a read arc into a consume/produce loop merged
  with the transition's arcs on the place (interleaving semantics only, not
  step semantics); `InhibitorToComplement` adds a complement place
  `<p>__bar` (initial k − m0(p), netted mirror arcs, so p + p__bar = k is a
  P-invariant) for an inhibited place with a bound k from its capacity or a
  semi-positive P-invariant, replaces `m(p) < w` by a read of `p__bar` with
  weight k − w + 1, then loops every read; an inhibited place with no bound
  is refused (`UnboundedError`). `Rewrite` does both and returns the net, the
  mapping back to the original and a report of every arc and bound.
  `CheckRewrite` builds both reachability graphs and checks the projection
  onto the original places is a bijection matching them edge for edge
  (verdict bisimilar, differ with a replayable counterexample, or
  inconclusive at the state budget). `RewriteDocument` does it on the
  editor's JSON-LD and seals the result; `testdata/golden.json` is the
  contract pflow-rs's `pflow-rewrite` is held to by CID. Tic-tac-toe with
  read-arc win claims: 7144 states on both sides.

- **`parser`: held to the net JSON Schema** (https://pflow.xyz/schema/net.json,
  written in pflow-xyz; vendored with its shared vectors under
  `parser/testdata/net-schema/`, sha256-pinned in `LOCK`). `net_schema_test.go`
  replays the vectors, checks that `ToJSON` writes only valid nets, reads
  `json.go`'s source so `FromJSON`/`ToJSON` use no key the schema lacks (and
  names the schema keys they ignore: `rate`, `offset`, `description`,
  `@type` and the top-level JSON-LD keys), and validates every net in the
  repository. Test-only dependency: `github.com/santhosh-tekuri/jsonschema/v6`
  (Apache-2.0). Three examples moved to the format the schema states:
  `examples/basic/sir_model.json` writes its counts and weights as vectors, and
  the sudoku generator and files type a net `PetriNet` (not `ColoredPetriNet`)
  and an arc `Arrow` (not `Arc`), as the editor requires.

- **`cel`: conformance v6, the net is the oracle** (byte-identical with
  pflow-rs; sha256 `6b276b4b...d52f8d`). The file gains `traces` (bounded
  reachability paths, each step's verdict and marking from the net's firing
  rule), `invariants` (P-invariants asserted after every step) and
  `trace_bounds`; the v5 sections are unchanged. New `TestConformanceTraces`
  and `TestConformanceInvariants`; `cel/internal/vectorsplit` slices carry
  `invariants` and `traces` per net, so each `//cel:conformance_<net>` target
  replays its own net's traces.
- **`examples/erc`: the ERC models fixed** (faults the pflow-rs contract
  backends found; pflow-rs's canonical list carries the same fixes). The
  schemas change, so their CIDs and generated Solidity change; the cel
  conformance vectors keep the pre-fix nets until pflow-rs regenerates them.
  - ERC-20 `transfer` and `burn` require `from == caller`: EIP-20 `transfer`
    "transfers `_value` amount of tokens to address `_to`" from the caller,
    and only `transferFrom` moves someone else's tokens (OpenZeppelin
    `ERC20.transfer` / `ERC20Burnable.burn` act on `_msgSender()`).
  - ERC-20 `approve` sets the allowance instead of adding to it, and only for
    the caller (`owner == caller`): EIP-20 `approve` "If this function is
    called again it overwrites the current allowance with `_value`". A binding
    `current` is pinned by the guard `current == allowances[owner][spender]`,
    an input arc takes it out and the output arc puts `amount` in.
  - ERC-721 arcs carry explicit values (`=1` on balances, `=to` on owners and
    approvals, `=isApproved` on operators) where they moved the default
    `amount`, which broke the model's own `ownership` constraint; transfer and
    burn clear the approval (EIP-721: "the approved address for this NFT" is
    reset on transfer; OpenZeppelin `ERC721._update`).
    `setApprovalForAll` keys the caller (`owner := caller`) and refuses
    `operator == address(0)` (OpenZeppelin `ERC721InvalidOperator`); `approve`
    refuses the current owner (OpenZeppelin 4.x `ERC721.approve`: "approval to
    current owner"); `burn` requires `owners[tokenId] == from`;
    `transferFrom` and `mint` refuse `to == address(0)` (EIP-721
    `transferFrom`: "Throws if `_to` is the zero address"; OpenZeppelin
    `ERC721InvalidReceiver`).
  - ERC-1155 `mint` is owner-only: an `owner` address state set at genesis
    and `caller == owner` (EIP-1155 leaves minting to the implementation;
    OpenZeppelin's presets gate it with `MINTER_ROLE`). `setApprovalForAll`
    keys the caller (EIP-1155: "Enable or disable approval for a third party
    ('operator') to manage all of the caller's tokens").
  - `codegen/solidity`: a literal arc value (`1`, `true`) is no longer
    emitted as a parameter or event field; a guard's reference to a state is
    never a parameter; an input arc on an address or bool map clears the slot
    (`delete`); `isApproved` is a `bool`; a scalar `owner` address state starts
    at the deployer. The generated ERC-20, ERC-721 and ERC-1155 now
    compile (next entry).
  - `examples/erc/erc_test.go` runs each model with contract semantics over a
    bounded random walk (5 seeds × 4000 steps) and checks every declared
    constraint (`conservation`, `non_negative`, `ownership`, plus exact
    ERC-721 balance counts) after each firing, and pins the stranger,
    approve-sets and owner-only cases. The tokenmodel/dsl ERC-20 fixtures
    mirror the fixed model.

- **`codegen/solidity`: generated contracts compile.** `currentEpoch` is
  declared for every schema (events always emit it, but only vesting schemas
  declared it), and a `balances` map keyed by id then account gets
  `balanceOf(address account, uint256 id)`. The new test helper
  `codegen/solidity/solctest` compiles the output with a real solc; CI pins
  0.8.28 and requires it.

- **`cel`: CEL validation of proposed firings**, a new Go module
  (`github.com/pflow-xyz/go-pflow/cel`, its own `go.mod`) that changes no
  existing package. `ValidateFiring` checks that a proposed transaction (net,
  input marking, transition, bindings, output marking) is a firing: enabled,
  guard true in CEL (cel-go), output equal to input plus the bound effect.
  `GuardToCEL` writes `tokenmodel/guard`'s AST as CEL text; `InitialMarking`
  is a pure value. Held, with pflow-rs's `pflow-cel`, to
  `cel/testdata/conformance.json`. Not tagged yet: `cel/go.mod` still
  replaces go-pflow with `../`. See `docs/cel-validation.md`.
- **`cel`: the Rust and Go validators compared on random walks.**
  `cel/cmd/celdiff` reads the walks pflow-rs's `cel_walks` example writes and
  requires the same CEL text and the same verdict for every firing.
- **`tokenmodel`: new optional schema fields**, all `omitempty`, so existing
  documents marshal to the same bytes: `Action.Access`, `Action.Bindings`,
  `Action.Errors`, `Action.Emits`, `State.Capacity`, `Arc.Batch`, and on
  `Schema` the types, roles, genesis, genesis events, errors, views and
  interfaces that the canonical contract standards declare.

- **`composite.SealNet` follows sealing contract version 2**
  (`composite.SealVersion`), as pflow.xyz does. JSON-LD drops a `null` inside a
  list, so `capacity: [null, 3]` and `[3]`, two different nets, had one CID. A
  `null` before a value is now sealed as `https://pflow.xyz/schema#null`;
  trailing nulls are still dropped. Only a document with a null before a value
  in a list gets a new CID.

- **`verify`: `bounded` reads declared capacities.** A place is bounded when it
  has a capacity, is covered by a semi-positive P-invariant, or has nothing
  that adds to it; when every place is, the answer is `proved` structurally,
  before any state search. Some nets that answered `unknown` at a small state
  budget now answer `proved`.

- **`stochastic`: the portable sampler is bit-identical on arm64.** Go fuses
  `x*y+z` into one instruction there, which moved the last digit of some runs.
  The products on the portable path are now rounded explicitly. amd64 results
  and every golden are unchanged, and CI runs the tests on arm64 too.

- **`lineage`: the model record**, a new package: where a net came from, its
  licence, a curator's verdict and marks on its places and transitions, in a
  JSON-LD object beside the net, so none of it moves the net's CID. It parses
  and validates records, writes the RFC 8785 payload a signature covers, and is
  held to the vectors pflow-xyz and pflow-rs share
  (`lineage/testdata/record-vectors.json`).

- **`cmd/pflow`: `pflow version` prints the version it was built from**
  (`v0.37.0` when installed at that tag, `devel` when the build carries none).
  It always printed `1.0.0`.

- Bazel builds and tests the `cel` module, one conformance target per net
  (`docs/bazel.md`).
- Example models and documentation text are CC0 1.0 (`LICENSE-CONTENT`); code
  stays MIT.

## v0.36.0

- **`composite`: four composition tools ported from pflow-rs** (`bundle_net`,
  `bundle_prove`, `bundle_check_proof`, `bundle_parts`), a new package that
  changes no existing one. A flattened bundle was not an ordinary pflow.xyz net,
  so the net tools could not read a composite; `bundle_net` writes it in the
  editor's JSON-LD, `bundle_prove` judges what each link does to the nets it
  joins and emits a `CompositionProof` record, `bundle_check_proof` re-checks
  one (pflow-rs's and this package's records check each other), and
  `bundle_parts` is a 13-part catalog. Held to `composite/testdata/composite.json`
  (see its README).
  `Opts.Context` and `CheckProofContext` stop a proof between searches.

## v0.35.0

- **Breaking: `reachability`'s `Live` means L4 liveness**, computed from the
  terminal strongly connected components of the reachability graph: every
  transition can always fire again. The old meaning, every transition fires
  somewhere, is `QuasiLive`; callers that relied on it switch to that.
  `Result.Liveness` holds true / false / unknown verdicts with a replayable
  witness, and a search that was cut short never answers true. `verify` gains
  `KindL4Live` (`l4-live`); `KindLive` stays L1.

## v0.34.0

A new package, `saga`, and two changes in `tokenmodel`.

- **`saga`: compensable steps as a Petri net.** A `Saga` is an ordered list of
  steps, each a forward transition paired with a compensation, plus the accounts
  the steps move tokens between. `ToMetaSubnet` emits a `metamodel.Subnet`
  (`ResourceNet`), in the manner of `workflow` and `statemachine`.
  - One control token walks forward through `next_<step>`, then is handed to a
    downward-only `unwind_<step>` chain on failure, so compensation of steps
    *k-1 … 1* in reverse is a property of the arcs. Per step, exactly one of
    `pending` / `done` / `failed` / `compensated` is marked. The terminals
    `completed` and `rolled_back` are exclusive because the control token is
    one — a P-invariant, proved `structural` by `verify`.
  - A final `commit` / `fail_commit` stage, so that compensation of the *last*
    step is reachable (without it `undo_<last>` is a dead transition).
  - Steps `Move(from, to, n)` between accounts as one weighted arc each way,
    netted per account. `SharedAccount` exposes an `account:<id>` port to
    `TokenLink` to another subnet; transition ports allow `EventLink` fusion.
  - Every emitted `Constraint` is proved a real invariant of the emitted net
    (`TestEveryEmittedConstraintIsATrueInvariant`). Local conservation is
    emitted only for a closed saga.
  - `saga.Stranded(graph, places...)`: reachable states from which none of the
    given places can be marked.
  - **Limit, tested:** a compensation reverses a step's moves, so it needs the
    credited account to still hold them. A subnet that can spend that credit
    strands the rollback (`TestCompensationStrandsWhenSomeoneElseSpendsTheCredit`).
    Also: no coloured tokens in `metamodel`, so no per-instance identity;
    compensations cannot fail; strictly linear. See `saga/README.md`.
  - `examples/custody_saga`: reserve → sign → broadcast with release reserve /
    void signature / cancel or replace, standalone and composed with a ledger
    and a chain — where an unconstrained `confirm` strands a failed commit and
    fusing it to `commit` does not.

- **`tokenmodel.Runtime` honours arc weights, inhibitor and read arcs**
  (`Arc.Weight`, `Arc.Type`). It moved one token per arc whatever the weight.
  Schemas that set neither field behave as before.
- **`tokenmodel/guard`: numbers are float64** (`7 / 2` is `3.5`), and a lone `&`
  or `|`, a single `=`, an unknown byte or an unterminated string is a parse
  error (the rest of the guard used to be dropped). `codegen/solidity` and
  `zkcompile` refuse `/`, `%` and decimal literals, which their targets compute
  differently.

## v0.33.0

One opt-in `stochastic.Options` field for scheduled SSA runs. Its zero value
is exactly the old behaviour: every scheduled run replays byte-identical
(`stochastic/testdata/scheduled/restart-streams.json`, recorded at v0.32.0,
default and portable sampler), and unscheduled runs are unaffected either way.

- **`Options.ContinueStreams bool`.** By default `SimulateSchedule` restarts
  realization r's sampler at `Seed+r` on every schedule segment, so a
  realization replays its first draws segment after segment — which inflates
  the spread on a Poisson source (eight one-hour segments at 10/h: sd ~25
  instead of sqrt(80) ~ 8.9) and moves the mean on a queue (found
  downstream by sim.pflow.xyz: the café served 164.2 against 121.3 in 8 h).
  With the flag:
  - realization r keeps one stream, seeded once at `Seed+r`, for the whole
    horizon;
  - the exponential race open at a boundary is carried over, not discarded:
    its unspent unit-exponential hazard is spent against the next segment's
    total propensity (random time change — exact in distribution for a
    piecewise-constant intensity, including across a zero-rate segment);
  - the run keeps one clock, so `OnFire`'s `t` is horizon time and delayed
    completions are not re-based per segment;
  - the scheduled `Result` carries `Series.StdDev` when `Realizations > 1`.

  A schedule whose boundaries change no rate is then invisible, bit for bit:
  per realization, the same transitions fire at the same instants with the
  same markings as the unscheduled run on the same seed, and `Final` is
  identical (`TestContinuedSplitIsInvisible`, on delay-free, timed and
  staged/guarded nets, both samplers). `Metrics.Throughput` and
  `Metrics.Mean`/`P95` agree to rounding only, because they are summed per
  segment. `Context`, `MaxSteps` and `MaxPlaceTokens` behave across
  continued segments exactly as across restarted ones. ODE and SDE refuse
  schedules and ignore the flag.

- **`docs/solver-matrix.md` citations renumbered.** Every
  `stochastic/stochastic.go:N` and `stochastic/schedule.go:N` citation was
  re-checked against the code it describes (many already pointed at
  unrelated lines before this change), and
  `TestSolverMatrixCitationsAnchored` now pins a sample of them to the text
  they cite, so an insertion above one fails `go test ./docs` instead of
  leaving the page silently wrong.

## v0.32.0

Three opt-in `stochastic.Options` fields bound one call's work and memory.
Each field's zero value is exactly the old behaviour — every portable, SDE,
scheduled and default-path golden regenerates byte-identical — and none of
the checks draws from the random stream, so a run that stays inside every
bound is the run it was without them.

- **`Options.Context context.Context`** cancels a call. The SSA checks it
  before each realization's first step and every 1024 steps after (so also
  between realizations and schedule segments); `SimulateSDE` at every grid
  point; `Forecast` before and after the (uninterruptible) solve. A cancelled
  call returns `nil` and an error wrapping `ctx.Err()`, so
  `errors.Is(err, context.Canceled)` / `context.DeadlineExceeded` holds.
- **`Options.MaxSteps int64`** is an SSA step budget shared by every
  realization and every schedule segment of one `Simulate` /
  `SimulateSchedule` / `Solve` call, on top of the per-realization
  1000000-step limit (which is still granted afresh per realization per
  segment). Exhaustion is reported like the existing limit — `Truncated`,
  `Diverged`, and a `Reason` naming the budget; realizations and segments
  after the point it ran out do not advance. Realizations run sequentially,
  so where it runs out is deterministic for a seed.
- **`Options.MaxPlaceTokens int`** caps any one place. A firing or delayed
  completion that would leave a place above it is undone and stops that
  realization before the time-weighted ledger (sized by the count) sees it;
  a start above the cap stops at t=0. `Truncated`, with a `Reason` naming the
  place, the count it would have reached and the cap.
- `Result.Reason` for a truncated SSA run is now the distinct stop reasons
  joined with `"; "` in the order they happened. A run stopped only by the
  per-realization limit carries exactly the text it always did.
- `MaxSteps` and `MaxPlaceTokens` are SSA-only; `Forecast` and `SimulateSDE`
  ignore them (fixed work), but every entry point refuses a negative value
  with an error.

## v0.31.0

- SSA and ODE results now set `Truncated`, `Diverged`, and `Reason` when a
  step limit stops the run before its horizon. Callers must not treat `Final`
  or trailing series values as a full-horizon answer in that case.
- SDE results now populate `Depleted` from the reported ensemble mean.
- Clarified that `stochastic.Options` controls horizon and sampling; model
  `Simulation.Solver.Tspan` and `.Dt` are hints for other clients.

## Unreleased (next version: v0.29.0)

### Breaking

- **`stochastic.Solve` / `Forecast` / `SimulateSDE` now reject
  `Options.Schedule` on the ODE and SDE paths instead of silently ignoring
  it.** `stochastic/solve.go`'s `refuseSchedule` is called from `Forecast`
  (`MethodODE`) and `SimulateSDE` (`MethodSDE`); both now return a non-nil
  `error` when `opts.Schedule` is non-empty, instead of the previous
  behavior of integrating a single constant rate per transition and
  returning a `Result` with `err == nil` — a **semantically wrong answer
  with no indication anything was ignored**.
  - **Who is affected**: any caller building `stochastic.Options{Schedule:
    ...}` (a piecewise-rate schedule, meaningful for `MethodSSA`/`Simulate`
    and `SimulateSchedule`) and passing it through with `Method: MethodODE`
    or `Method: MethodSDE`, whether via `stochastic.Solve` or by calling
    `Forecast` / `SimulateSDE` directly.
  - **What changes for them**: a call that previously returned `(result,
    nil)` — with `result` computed as if `Schedule` had never been set —
    now returns `(nil, err)`, where `err`'s message names the method and
    points at the discrete engine (`MethodSSA`: `Simulate` or
    `SimulateSchedule`) as the one that honours a schedule segment by
    segment. Callers that pass `Schedule` only for `MethodSSA` (its
    intended use) are unaffected.
  - **Why this is the correct fix, not a regression**: the ODE and SDE
    engines integrate one constant rate per transition; a schedule handed
    to either was always being silently flattened to its first (or only)
    segment, which is indistinguishable from success in the returned
    `Result`. An explicit error is strictly safer than a quiet wrong
    number.
