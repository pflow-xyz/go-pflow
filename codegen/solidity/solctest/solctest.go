// Package solctest compiles generated Solidity with a real solc in tests, so a
// contract that only looks right as text (an undeclared identifier, a view of
// the wrong arity) fails the test instead of the deploy.
//
// solc is found as $SOLC, else `solc` on PATH. Without one the test skips,
// unless PFLOW_REQUIRE_SOLC=1, which CI sets so a missing compiler fails there
// instead of passing silently. CI pins the version (0.8.28) and its checksum in
// .github/workflows/test.yml.
package solctest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Find returns the solc to use, skipping the test (or failing it, under
// PFLOW_REQUIRE_SOLC=1) when there is none.
func Find(t testing.TB) string {
	t.Helper()
	solc := os.Getenv("SOLC")
	if solc == "" {
		if p, err := exec.LookPath("solc"); err == nil {
			solc = p
		}
	}
	if solc == "" {
		if os.Getenv("PFLOW_REQUIRE_SOLC") == "1" {
			t.Fatal("PFLOW_REQUIRE_SOLC=1 but no solc: set $SOLC or put solc on PATH")
		}
		t.Skip("no solc ($SOLC or PATH); set PFLOW_REQUIRE_SOLC=1 to make this a failure")
	}
	return solc
}

// Compile writes src to <name>.sol in a temp dir and compiles it to bytecode,
// failing the test with solc's own diagnostics if it does not compile.
// Warnings are logged, not failed: the generator's output is not warning-free
// (and neither is pflow-rs's), and this gate is about whether it compiles.
func Compile(t testing.TB, name, src string) {
	t.Helper()
	solc := Find(t)
	path := filepath.Join(t.TempDir(), name+".sol")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(solc, "--bin", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%s.sol does not compile with %s: %v\n%s", name, solc, err, out)
	}
	if strings.Contains(string(out), "Warning:") {
		t.Logf("%s.sol compiles with warnings:\n%s", name, out)
	}
}
