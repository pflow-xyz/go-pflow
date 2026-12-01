# Makefile for go-pflow

.PHONY: help build test test-coverage clean install fmt fmt-check vet lint ssa-goldens scheduled-goldens examples run-basic run-neural run-monitoring run-visualization run-coffeeshop run-coffeeshop-sim run-coffeeshop-sla run-coffeeshop-inventory run-coffeeshop-happy rebuild-all-svg check all verify bazel-test gazelle

# Default target
help:
	@echo "Available targets:"
	@echo "  make build           - Build the pflow CLI tool"
	@echo "  make test            - Run all tests"
	@echo "  make test-coverage   - Run tests with coverage report"
	@echo "  make clean           - Remove build artifacts and generated files"
	@echo "  make install         - Install the pflow CLI tool"
	@echo "  make fmt             - Format all Go code"
	@echo "  make fmt-check       - Fail if any Go file is not gofmt-clean"
	@echo "  make vet             - Run go vet on all packages"
	@echo "  make lint            - Run static analysis (requires golangci-lint)"
	@echo "  make check           - Run fmt-check, vet, and tests (does not rewrite files)"
	@echo "  make all             - Run check and build"
	@echo "  make examples        - Build all example programs"
	@echo "  make run-basic       - Run basic example"
	@echo "  make run-neural      - Run neural ODE example"
	@echo "  make run-monitoring  - Run monitoring demo"
	@echo "  make run-visualization - Generate workflow/statemachine SVG examples"
	@echo "  make run-coffeeshop  - Run coffee shop demo (all features)"
	@echo "  make run-coffeeshop-sim - Run coffee shop simulator with verbose logging"
	@echo "  make run-coffeeshop-sla - Run coffee shop SLA stress test"
	@echo "  make run-coffeeshop-inventory - Run coffee shop inventory stress test"
	@echo "  make run-coffeeshop-happy - Run coffee shop happy customer scenario (90%+ satisfied)"
	@echo "  make rebuild-all-svg - Regenerate all SVG visualizations"
	@echo "  make ssa-goldens     - Regenerate the portable SSA goldens (deliberate act, see stochastic/testdata/README.md)"
	@echo "  make verify          - The cel module (its own go.mod): gofmt, vet, tests and the shared CEL conformance vectors; then bazel test //cel/... if bazel is on PATH"
	@echo "  make bazel-test      - The hermetic Bazel graph as CI runs it: gazelle drift check, then bazel test //..."
	@echo "  make gazelle         - Regenerate BUILD.bazel files"
	@echo "  make scheduled-goldens - Regenerate the scheduled+staged SSA golden against the pflow showcase (deliberate act, see stochastic/testdata/README.md)"

# Build the main CLI tool
build:
	@echo "Building pflow CLI..."
	go build -o bin/pflow ./cmd/pflow

# Run all tests
test:
	@echo "Running tests..."
	go test ./... -v

# Run tests with coverage
test-coverage:
	@echo "Running tests with coverage..."
	go test ./... -coverprofile=coverage.txt -covermode=atomic
	go tool cover -func=coverage.txt

# Clean build artifacts
clean:
	@echo "Cleaning build artifacts..."
	rm -rf bin/
	rm -f coverage.txt
	rm -f **/*.svg
	rm -f **/*.png
	rm -f **/results.json
	go clean ./...

# Install the CLI tool
install:
	@echo "Installing pflow CLI..."
	go install ./cmd/pflow

# Format all Go code
fmt:
	@echo "Formatting Go code..."
	go fmt ./...

# Fail if any Go file is not gofmt-clean (lists the offenders).
# The exit status of gofmt itself is checked separately from its output, so a
# missing or broken toolchain fails the gate instead of silently passing it.
# The offenders go to stderr with a plain redirect: `tee /dev/stderr` truncates
# the log when stderr is a regular file (make fmt-check > log 2>&1).
fmt-check:
	@echo "Checking gofmt..."
	@out=$$(gofmt -l .) || exit 1; \
	if [ -n "$$out" ]; then \
		echo "Not gofmt-clean:" >&2; \
		echo "$$out" >&2; \
		exit 1; \
	fi

# Run go vet
vet:
	@echo "Running go vet..."
	go vet ./...

# Run static analysis (requires golangci-lint)
lint:
	@echo "Running golangci-lint..."
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not found. Install it from https://golangci-lint.run/"; \
	fi

# Check code quality (fmt-check, not fmt: reproduce CI rather than repair drift)
check: fmt-check vet test

# Build everything
all: check build

# Build all example programs
examples:
	@echo "Building examples..."
	@echo "  - Basic example"
	@go build -o bin/basic examples/basic/main.go
	@echo "  - Event log demo"
	@go build -o bin/eventlog_demo examples/eventlog_demo/main.go
	@echo "  - Mining demo"
	@go build -o bin/mining_demo examples/mining_demo/main.go
	@echo "  - Monitoring demo"
	@go build -o bin/monitoring_demo examples/monitoring_demo/main.go
	@echo "  - Incident simulator"
	@go build -o bin/incident_simulator examples/incident_simulator/main.go
	@echo "  - Neural ODE examples"
	@go build -o bin/neural_demo examples/neural/cmd/demo/main.go
	@go build -o bin/neural_main examples/neural/cmd/main/main.go
	@go build -o bin/neural_reverse examples/neural/cmd/reverse/main.go
	@echo "  - Dataset comparison examples"
	@go build -o bin/synthetic_sir examples/dataset_comparison/cmd/synthetic_sir/main.go
	@go build -o bin/measles_sir examples/dataset_comparison/cmd/measles_sir/main.go
	@go build -o bin/measles_sir_fixed examples/dataset_comparison/cmd/measles_sir_fixed/main.go
	@go build -o bin/covid_seir examples/dataset_comparison/cmd/covid_seir/main.go
	@echo "  - Game AI examples"
	@go build -o bin/tictactoe examples/tictactoe/cmd/*.go
	@go build -o bin/nim examples/nim/cmd/*.go
	@go build -o bin/connect4 examples/connect4/cmd/*.go
	@echo "  - Chess problem examples"
	@go build -o bin/chess examples/chess/cmd/*.go
	@echo "  - Knapsack example"
	@go build -o bin/knapsack examples/knapsack/cmd/*.go
	@echo "  - Visualization demo"
	@go build -o bin/visualization_demo examples/visualization_demo/main.go
	@echo "Done building examples!"

# Run basic example
run-basic:
	@echo "Running basic example..."
	@go run examples/basic/main.go

# Run neural ODE example
run-neural:
	@echo "Running neural ODE example..."
	@go run examples/neural/cmd/main/main.go

# Run monitoring demo
run-monitoring:
	@echo "Running monitoring demo..."
	@go run examples/monitoring_demo/main.go

# Run visualization demo (generates workflow and statemachine SVGs)
run-visualization:
	@echo "Running visualization demo..."
	@cd examples/visualization_demo && go run main.go

# Run coffee shop demo (all features)
run-coffeeshop:
	@echo "Running coffee shop demo..."
	@go run ./examples/coffeeshop/cmd

# Run coffee shop simulator with verbose logging
# Usage: make run-coffeeshop-sim [DURATION=2h] [CUSTOMERS=100]
DURATION ?= 2h
CUSTOMERS ?= 0
run-coffeeshop-sim:
	@echo "Running coffee shop simulator with verbose logging..."
	@go run ./examples/coffeeshop/cmd/sim

# Run coffee shop SLA stress test (induces SLA violations)
run-coffeeshop-sla:
	@echo "Running coffee shop SLA stress test (will generate SLA violations)..."
	@go run ./examples/coffeeshop/cmd/sim -config sla

# Run coffee shop inventory stress test (induces inventory warnings/stockouts)
run-coffeeshop-inventory:
	@echo "Running coffee shop inventory stress test (will generate inventory warnings)..."
	@go run ./examples/coffeeshop/cmd/sim -config inventory

# Run coffee shop happy customer scenario (optimized for 90%+ satisfaction)
run-coffeeshop-happy:
	@echo "Running coffee shop happy customer scenario (targeting 90%+ satisfaction)..."
	@go run ./examples/coffeeshop/cmd/sim -config happy

# Rebuild all SVG visualizations
rebuild-all-svg:
	@echo "Regenerating all SVG visualizations..."
	@echo ""
	@echo "=== Basic Examples ==="
	@cd examples/basic && go run main.go
	@echo ""
	@echo "=== Neural ODE Examples ==="
	@cd examples/neural/cmd/main && go run main.go
	@cd examples/neural/cmd/reverse && go run main.go
	@echo ""
	@echo "=== Dataset Comparison Examples ==="
	@cd examples/dataset_comparison && go run cmd/synthetic_sir/main.go
	@cd examples/dataset_comparison && go run cmd/measles_sir/main.go
	@cd examples/dataset_comparison && go run cmd/measles_sir_fixed/main.go
	@cd examples/dataset_comparison && go run cmd/covid_seir/main.go
	@echo ""
	@echo "=== Process Mining Examples ==="
	@cd examples/eventlog_demo && go run main.go
	@cd examples/mining_demo && go run main.go
	@cd examples/monitoring_demo && go run main.go
	@cd examples/incident_simulator && go run main.go --regression-test
	@echo ""
	@echo "=== Game AI Examples ==="
	@cd examples/tictactoe/cmd && go run $$(ls *.go | grep -v _test.go)
	@cd examples/nim/cmd && go run *.go --player-x=ode --player-o=optimal
	@cd examples/connect4/cmd && go run *.go --player-x=ode --player-o=random
	@echo ""
	@echo "=== Sudoku Example ==="
	@cd examples/sudoku/cmd && go run *.go
	@echo ""
	@echo "=== Chess Problem Examples ==="
	@cd examples/chess/cmd && go run *.go --problem=queens --size=8 --strategy=backtrack
	@cd examples/chess/cmd && go run *.go --problem=knights --size=5
	@cd examples/chess/cmd && go run *.go --problem=rooks --size=8
	@echo ""
	@echo "=== Knapsack Example ==="
	@cd examples/knapsack/cmd && go run *.go
	@echo ""
	@echo "=== Visualization Demo (Workflow & StateMachine) ==="
	@cd examples/visualization_demo && go run main.go
	@echo ""
	@echo "✓ All SVG files regenerated!"

# Regenerate the portable SSA goldens (stochastic/testdata/portable/*.json),
# the byte-exact contract with pflow-rs, pflow-xyz and pflow-jl. A deliberate
# act, never a test side effect: a golden that changes is a finding about the
# engine. Copies in the other repos must be refreshed byte-identical afterwards.
ssa-goldens:
	@echo "Regenerating portable SSA goldens..."
	go run ./cmd/ssa-goldens -o stochastic/testdata/portable

# Regenerate the scheduled+staged SSA golden (stochastic/testdata/scheduled/*.json)
# against the pflow showcase's cafe-service.json — SimulateSchedule/ExpandStages
# with per-realization marking carry across schedule boundaries (the v0.28.1 fix),
# plus the Forecast refusal reason string for the same model. Requires a
# pflow-xyz checkout as a sibling of this one (../pflow-xyz); override with
# -showcase if yours lives elsewhere. A deliberate act, never a test side effect.
scheduled-goldens:
	@echo "Regenerating scheduled+staged SSA golden..."
	go run ./cmd/scheduled-goldens -showcase ../pflow-xyz/examples/showcase/cafe-service.json -o stochastic/testdata/scheduled

# Quick check before publishing
publish-check: clean check
	@echo "Running full build test..."
	@go build ./...
	@echo ""
	@echo "✓ All checks passed! Repository is ready for publishing."
	@echo ""
	@echo "Next steps:"
	@echo "  1. git add ."
	@echo "  2. git commit -m 'Prepare for publication'"
	@echo "  3. git push"

# The cel package is its own Go module (cel/go.mod), so cel-go and its
# protobuf dependencies stay out of this module: `go test ./...` at the root
# does not reach it. verify runs it, including the CEL conformance vectors
# (cel/testdata/conformance.json, byte-identical in pflow-rs, its sha256
# pinned in both), and compares pflow-rs's copy when that repo is checked out
# beside this one (PFLOW_RS).
#
# verify runs both builds: the go toolchain first (needs nothing but go), then,
# when bazelisk or bazel is on PATH, the hermetic Bazel targets for the same
# module: bazel test //cel/... (the whole-file test with its pin, and one target
# per net, //cel:conformance_<net>; docs/bazel.md). BAZEL=none skips the Bazel
# half; with no bazel binary it is skipped with a note, never silently passed.
PFLOW_RS ?= ../pflow-rs
BAZEL ?= $(shell command -v bazelisk 2>/dev/null || command -v bazel 2>/dev/null || echo none)
verify:
	cd cel && test -z "$$(gofmt -l .)" && go vet ./... && go test -count=1 ./...
	@if [ -f "$(PFLOW_RS)/crates/pflow-cel/testdata/conformance.json" ]; then \
		cmp cel/testdata/conformance.json "$(PFLOW_RS)/crates/pflow-cel/testdata/conformance.json" && \
		echo "conformance.json is byte-identical in $(PFLOW_RS)"; \
	else echo "no pflow-rs checkout at $(PFLOW_RS): the pinned sha256 is the check"; fi
	@if [ "$(BAZEL)" = none ]; then \
		echo "no bazelisk/bazel on PATH: skipped bazel test //cel/... (the go run above covered the same tests)"; \
	else \
		echo "$(BAZEL) test //cel/..."; \
		"$(BAZEL)" test //cel/...; \
	fi

# The whole hermetic graph, as CI's bazel job runs it: BUILD files checked
# against the sources (gazelle -mode=diff), then every test target.
bazel-test:
	@if [ "$(BAZEL)" = none ]; then echo "bazel-test needs bazelisk or bazel on PATH" >&2; exit 1; fi
	"$(BAZEL)" run //:gazelle -- -mode=diff
	"$(BAZEL)" test //...

# Regenerate BUILD.bazel files after adding, moving or importing Go files.
gazelle:
	@if [ "$(BAZEL)" = none ]; then echo "gazelle needs bazelisk or bazel on PATH" >&2; exit 1; fi
	"$(BAZEL)" run //:gazelle
