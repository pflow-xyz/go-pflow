# Bazel across the contract-codegen repos

Why: seal off parts of the system while iterating. Every standard × backend
pair is its own hermetic build-and-test target, so changing one standard (or
one backend) rebuilds and re-verifies only what depends on it, and the rest
comes from cache (local `--disk_cache`, or the shared `bazel.stackdump.com`).

Repos: **pflow-rs** (standards, pflow-solidity, pflow-cel), **go-pflow**
(Go cel), **pflow-solana**, **pflow-cosmwasm**, later **ontology-pflow-xyz**.
`make verify` stays the one command in each, as a thin wrapper over
`bazel test`.

## Part 1, done: go-pflow's cel module (this repo)

- `cel/` keeps its own `go.mod` (cel-go stays out of the core module), but is
  in the one Bazel graph. gazelle's `go_deps` takes a single `from_file`, so
  `go.bazel.work` lists both modules (`use . ./cel`) and `go_deps` reads that.
  It is deliberately **not** named `go.work`: the go command ignores it, and
  root `go test ./...` keeps its old scope. cel-go's own BUILD files are
  regenerated (`gazelle_override(build_file_generation = "on")`), so its protos
  come precompiled from the Go modules rather than from a protoc build.
- `//cel:cel_test`: the whole `testdata/conformance.json`, its sha256 pin
  (`cel/conformance_test.go`, the same value pflow-rs pins) and the unit tests.
- `//cel:conformance_<net>`: one `go_test` per net in the vectors (14
  standards + 12 legacy nets), e.g. `//cel:conformance_pflow_ERC20`,
  `//cel:conformance_go_pflow_ERC20Token`. The genrule `:conformance_vectors`
  runs `//cel/internal/vectorsplit` to cut the file into one slice per net
  (version, the net, its guards / initial markings / firings / invariants /
  traces, and the net's own `trace_bounds` (the shared domains, that net's
  graphs and refuted invariants); never `about`. Written as pflow-rs's
  `conformance_split` writes them, byte for byte, so one trace edit moves one
  slice). Each target reads only its slice
  (`CEL_CONFORMANCE_VECTORS`), and its only test source is
  `conformance_vectors_test.go`; the pin lives in another file. Measured: an
  edit to one pflow/ERC20 firing gives `Executed 1 out of 26 tests`.
- Suites: `//cel:conformance` (all + `:cel_test`), `:conformance_standards`
  (the 14 of `standards::all()`), `:conformance_legacy`.
- Drift guard: `CONFORMANCE_NETS` in `cel/conformance.bzl` must equal the
  file's nets, or the split fails the build and names the net. A new standard
  in pflow-rs therefore cannot go untested here.
- `make verify` = the go run (gofmt, vet, `go test`, cmp with `../pflow-rs`)
  **then** `bazel test //cel/...` when bazelisk/bazel is on PATH (`BAZEL=none`
  skips it). `make bazel-test` = CI's bazel job (gazelle drift + `//...`).
  Both builds are kept: Go module consumers never see Bazel.

## Part 2, status (2026-12-01)

Built, each in its own repo's `docs/bazel.md`, on branches `feat/bazel`:

- **pflow-rs** (pflow-xyz/pflow-rs#25, merged as 74ba13b). rules_rust 0.75.0, Rust 1.99.1, Bazel
  7.6.1. `//standards:<std>` slices, `//backends/cel:<std>_conformance`
  (+ the 12 legacy nets), and `//backends/solidity:<std>_codegen` /
  `_conformance` / `_test` with solc 0.8.28 and Foundry v1.10.1 sha-pinned
  and run offline. `standards.bzl` is there (STANDARDS, LEGACY_NETS,
  DIFFERENTIAL), and `//manifests:all`. Measured: one ERC20 vector edited
  gives `Executed 2 out of 47` matrix tests.
- **pflow-cosmwasm** (pflow-xyz/pflow-cosmwasm#4). pflow-rs comes in as a crate_universe git dependency
  (Cargo.lock's rev), not a `bazel_dep` yet: its pinned rev has no
  MODULE.bazel, so `standards.bzl` and the vectors splitter are copies until
  the rev moves past pflow-rs#25. Per standard: `_codegen`, `_conformance`,
  `_wasm` (wasm32 through a transition, wasm-opt version_133,
  cosmwasm-check 3.0.11 built from its `.crate`), `_test`. One deviation from
  the plan below: the Bazel `.wasm` declares `requires_staking`, because
  crate_universe unifies features across dev-dependencies. That repo's
  `docs/bazel.md` has the details.

**pflow-solana: not started** (its phase-2 PR was still open). What applies
when it is: the "Solana, honestly" plan below, unchanged, plus these lessons
from the two repos above.

- crate_universe needs only the workspace root's Cargo.toml in `manifests`
  (it reads the members).
- A crate that `include_str!`s outside its own directory breaks once
  crate_universe vendors it alone (pflow-solidity's `../../../pflow-cel/...`).
  Fix it with a crate annotation: a patch plus `compile_data`, with the path
  passed in through `rustc_env` `$(execpath)`, which rules_rust makes absolute.
- In a git dependency, rules_rust cannot resolve `version.workspace = true`,
  so `CARGO_PKG_VERSION` is `0.0.0`. Fix it with an extra `rustc_env_files`
  entry; plain `rustc_env` does not override the crate's own env file.
- cosmwasm-derive's `#[entry_point]` emits the wasm exports only when
  `CARGO_PRIMARY_PACKAGE` is set; set it on the contract cdylib. Anchor's
  macros may read Cargo env vars too, so check that before trusting a
  Bazel-built `.so`.
- Tests that read fixtures through `env!("CARGO_MANIFEST_DIR")` need it set
  to the package path, relative to the runfiles root (the macros in
  pflow-rs's `bazel/rust.bzl`).
- A `test_suite`'s `tags` filter its tests. Do not tag a per-standard suite
  whose members are tagged differently.
- One compiled test binary, run per standard with a slice (`sh_test` +
  `run_with_env.sh`), must not carry the whole file as data, or every
  per-standard target re-runs on any edit.
- Its LiteSVM tests are per-standard `rust_test`s over the `.so`, on
  `@pflow_rs//backends/cel:vectors/<std>.json` once it depends on the module.
- The genrule around `cargo-build-sbf` stays the non-hermetic seam: Linux
  x86_64 only, with `target_compatible_with`.

## Part 2, the design for the Rust repos

### Toolchains and dependencies

- **rules_rust** with `rust.toolchain(versions = [<rust-toolchain.toml>])` and
  **crate_universe** `crate.from_cargo(cargo_lockfile = "//:Cargo.lock",
  manifests = [every workspace Cargo.toml])`. One `crates` repo per repo;
  `Cargo.lock` stays the source of truth (cargo keeps working); repin only by
  `CARGO_BAZEL_REPIN=1 bazel mod tidy`, so CI fails on drift (as `--locked`).
  rules_rust and the Rust toolchain versions are pinned **graph-wide** (the same
  line in all four repos) so actions share remote-cache keys, as rules_go 0.61.1
  and Go 1.26.0 are here.
- **Solidity (pflow-rs):** `http_file` solc 0.8.28 per platform, sha256-pinned
  (linux-amd64 `solc-linux-amd64-v0.8.28+commit.7893614a`,
  `9a0fb7e0db2c0641dbae1c5cc645dc686820c83af516226abb1c0a2f76636f25`, as CI
  already pins; macOS from `binaries.soliditylang.org/macosx-amd64/list.json`).
  Foundry's `forge` as a sha-pinned release `http_archive`, run with
  `FOUNDRY_OFFLINE=true` and `solc = <that file>` so it never downloads a
  compiler; forge-std as an `http_archive` at a fixed commit. Hermetic.
- **CosmWasm (pflow-cosmwasm):** contracts built by rules_rust for
  `wasm32-unknown-unknown` through a platform transition (release profile
  flags in the rule, not Cargo profiles); `wasm-opt` from binaryen
  `version_133` (`http_archive`, sha256); `cosmwasm-check` 3.0.11 built from
  crates.io via crate_universe as a tool. `wasm-parity` becomes a `rust_test`
  with the `.wasm` as data. Hermetic. Not promised: byte-identical `.wasm` with
  the cargo build; the check is cosmwasm-check plus the parity walks.
- **Solana (pflow-solana), honestly:** `anchor build` drives `cargo-build-sbf`,
  which wants platform-tools in `~/.cache/solana`, a `CARGO_HOME` and crates
  from the network, and compiles a whole program in one cargo invocation. The
  plan is "hermetic enough": platform-tools v1.57, the Agave 4.1.2 release
  (`cargo-build-sbf`) and the Anchor 1.2.2 CLI as sha-pinned `http_archive`s;
  the Anchor workspace's crates vendored (`cargo vendor`, committed or an
  `http_archive` of the vendor tarball) and built `--offline` with a sandboxed
  `CARGO_HOME` and `HOME`, in one `genrule` per program (`<std>_codegen` output
  `<std>.so`). What stays non-hermetic: the action is one monolithic cargo run
  (no per-crate caching inside it), it is Linux x86_64 only (gir; the targets
  carry `target_compatible_with` so `bazel test //...` on a Mac skips rather
  than fails), and cargo-build-sbf's internals are trusted, not sandbox-proven.
  The LiteSVM parity tests are ordinary `rust_test`s over the `.so`, cacheable.

### Target naming

Standard ids are the `pflow/<Name>` ids of `standards::all()`; `<std>` is the
name after `pflow/`, spelt as there (`ERC20`, `AccessControlEnumerable`).

| Label | What |
|---|---|
| `//standards:<std>` | that standard's net, one slice of `standards.json` (pflow-rs; split by a genrule as `//cel:conformance_vectors` does here) |
| `//standards:all` | every slice; `//standards:standards_json` is the whole dump |
| `//backends/<backend>:<std>_codegen` | the backend's generated code for that standard (`.sol`, Anchor crate / `.so`, CosmWasm crate / `.wasm`, CEL guard text) |
| `//backends/<backend>:<std>_test` | the backend's own tests on it (forge tests, LiteSVM parity, cw-multi-test + wasm parity) |
| `//backends/<backend>:<std>_conformance` | that standard's slice of `conformance.json` run against the backend |
| `//standards:<std>_verify` | test_suite: every backend's `_test` and `_conformance` for `<std>` in this repo |

Backends: `solidity`, `cel` (pflow-rs); `cel_go` (go-pflow, today spelt
`//cel:conformance_pflow_<std>`; an alias can give it this name); `solana`;
`cosmwasm`. `//backends/<backend>` is a BUILD-only package; crates do not move.
Every target is tagged `std:<std>` and `backend:<backend>`, so slices of the
matrix are `bazel test //... --test_tag_filters=std:ERC20`. The 14 names live in
one `standards.bzl` in pflow-rs, loaded by every repo through the module dep,
with a test (like the split guard here) that fails when it and
`standards::all()` differ. A macro `standard_backend(backend, codegen_tool,
test_rule)` stamps out the three targets per standard.

### How standards.json and conformance.json flow

pflow-rs is the producer: `standards.json` (`--example standards_dump`) and
`conformance.json` (`--example gen_conformance`), each with a
`diff_test` against a genrule that regenerates it (today's `cmp` in
`make verify-cel`). Consumers already pin pflow-rs by git rev in Cargo.toml
(`rev = "10e3500…"` in solana and cosmwasm). Bazel uses **the same rev**:

- Code consumers (solana, cosmwasm): `bazel_dep(name = "pflow_rs")` +
  `git_override(commit = <the Cargo rev>)` once pflow-rs has a MODULE.bazel,
  for `@pflow_rs//standards:<std>`, the conformance slices and `standards.bzl`.
  A small test asserts `MODULE.bazel`'s commit equals Cargo.toml's rev, so the
  two pins cannot drift; bump both in one commit.
- Data-only consumers (go-pflow, the ontology): `http_archive` of the GitHub
  tarball at that commit, `sha256`-pinned, with a `build_file` exporting the
  two JSON files. No rules_rust in their graph.
- The committed copies stay (go-pflow's `cel/testdata/conformance.json`,
  cosmwasm's `conformance/testdata/`, solana's `testdata/`), because `go test`
  and `cargo test` must work without Bazel and module zips must be
  self-contained; their sha256 pins stay too. Bazel adds a `diff_test` of each
  copy against the pinned upstream file, replacing `cmp ../pflow-rs/...`, which
  only ran when a sibling checkout happened to exist.

Effect: a change to one standard in pflow-rs regenerates both JSON files, but
only that standard's slices change, so after the consumer bumps the rev only
`//backends/*:<std>_*` re-run in every repo.

### Ontology regen as a target

ontology-pflow-xyz: `py_binary` `//extract:contracts` (rules_python with a
pinned interpreter and a locked requirements file) over every backend's
contract manifest (`@pflow_rs//manifests:all` from
`pflow-contract-manifest`, and solana's and cosmwasm's when they emit them,
through the same pinned-rev deps). Genrule `//generated:contracts_ttl` writes
`contracts.ttl`; a `diff_test` holds the committed `generated/contracts.ttl`
to it, and `bazel run //generated:contracts_update` writes it back (through
`BUILD_WORKSPACE_DIRECTORY`). A manifest change in one backend reruns only this
extraction and its checks.

### `make verify` as the wrapper

Each repo: `verify: ; bazel test //...` (plus the gazelle / crate_universe
drift checks), `verify STD=ERC20` → `bazel test //... --test_tag_filters=std:ERC20`,
`verify BACKEND=solana` likewise. The cargo-driven recipe stays as
`verify-cargo` until the Bazel run is shown to cover it (same tests, same
mutants), then the old one is deleted. CI runs `bazel test //...` on Linux with
`--config=remote` (uploads on push only, as here); pflow-solana's job runs on an
x86_64 runner or gir.

### Order of work

1. pflow-rs: MODULE.bazel, crate_universe, `//standards`, `standards.bzl`,
   `//backends/solidity`, `//backends/cel`.
2. pflow-cosmwasm (the most hermetic backend).
3. pflow-solana (the least; the genrule above).
4. go-pflow: `http_archive` of pflow-rs and the `diff_test` of
   `cel/testdata/conformance.json`; `cel_go` aliases.
5. ontology-pflow-xyz: `//generated:contracts_ttl`.
