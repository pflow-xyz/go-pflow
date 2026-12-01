// Package cel validates proposed Petri-net firings, with guards written in
// CEL (Google's Common Expression Language).
//
// Validation, not execution: a transaction is a proposed firing (a net, an
// input marking, a transition, the transaction's bindings and the output
// marking it claims), and ValidateFiring only asserts that it is one. It is
// valid iff
//
//	(a) the input marking enables the transition: every normal or read arc
//	    from a token place finds at least its weight, no inhibitor arc finds
//	    its weight, and no token place ends above its capacity;
//	    the caller passes the transition's access modifier (onlyOwner,
//	    onlyRole(R)), else the violation is Unauthorized;
//	(b) the transition's guard, translated to CEL by GuardToCEL, evaluates to
//	    true over the input marking and the bindings;
//	(c) the proposed output marking equals the input marking plus the
//	    transition's (bound) incidence column.
//
// Each failure is a *Violation whose Kind names the rule broken and, where
// the standard mandates a custom error for the refusal (OpenZeppelin's
// ERC20InsufficientBalance for the first failing guard clause, or the
// access modifier's), CustomError names it, as the conformance vectors'
// expect.error does (since version 3).
//
// InitialMarking is a pure value: the point each place picks out of the unit,
// tensored together (Point, Tensor), so genesis is not a special case.
//
// This is a separate Go module (github.com/pflow-xyz/go-pflow/cel) so that
// cel-go and its protobuf dependencies stay out of go-pflow's core module.
// The guard AST it reads is go-pflow's tokenmodel/guard, the same one
// codegen/solidity translates. pflow-rs's pflow-cel crate implements the same
// API, and both are held to testdata/conformance.json, committed identically
// in both repos: the same verdicts and, byte for byte, the same CEL text.
// See docs/cel-validation.md.
package cel
