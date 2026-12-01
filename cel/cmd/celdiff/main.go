// Command celdiff is the Go half of the CEL differential (pflow-rs's A10):
// it reads, on stdin, JSON lines that pflow-rs's
// `cargo run --release -p pflow-cel --example cel_walks` writes (seeded
// random walks over pflow_tokenmodel::standards::all(), each firing with the
// verdict pflow-cel in Rust gave it and each net with the CEL text Rust
// wrote for every guard and access conjunct) and requires go-pflow's cel to
// write the same CEL text, byte for byte, and to give every firing the same
// verdict: valid, or the same violation kind, place and custom error.
//
//	cargo run -q --release -p pflow-cel --example cel_walks | go run ./cmd/celdiff
//
// From pflow-rs: make cel-differential GO_PFLOW=<go-pflow checkout>. Exits 1
// on any difference, printing the first ones.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/pflow-xyz/go-pflow/cel"
)

type verdict struct {
	Valid     bool   `json:"valid"`
	Violation string `json:"violation,omitempty"`
	At        string `json:"at,omitempty"`
	Error     string `json:"error,omitempty"`
}

type guardText struct {
	Transition     string  `json:"transition"`
	CEL            *string `json:"cel"`
	AccessCEL      *string `json:"access_cel"`
	Untranslatable bool    `json:"untranslatable,omitempty"`
}

type record struct {
	Kind       string          `json:"kind"`
	Net        string          `json:"net"`
	Value      json.RawMessage `json:"value"`
	Guards     []guardText     `json:"guards"`
	Seed       uint64          `json:"seed"`
	Step       int             `json:"step"`
	Transition string          `json:"transition"`
	Bindings   json.RawMessage `json:"bindings"`
	MarkingIn  json.RawMessage `json:"marking_in"`
	MarkingOut json.RawMessage `json:"marking_out"`
	Verdict    verdict         `json:"verdict"`
}

func main() {
	nets := map[string]*cel.Net{}
	var firings, guards, diffs int
	report := func(format string, a ...any) {
		diffs++
		if diffs <= 20 {
			fmt.Fprintf(os.Stderr, format+"\n", a...)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<28)
	for sc.Scan() {
		var r record
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.UseNumber()
		if err := dec.Decode(&r); err != nil {
			fmt.Fprintln(os.Stderr, "celdiff: bad line:", err)
			os.Exit(2)
		}
		switch r.Kind {
		case "net":
			var n cel.Net
			d := json.NewDecoder(bytes.NewReader(r.Value))
			d.UseNumber()
			if err := d.Decode(&n); err != nil {
				fmt.Fprintf(os.Stderr, "celdiff: net %s: %v\n", r.Net, err)
				os.Exit(2)
			}
			nets[r.Net] = &n
			for _, g := range r.Guards {
				guards++
				c, ok, err := cel.ActionGuardCEL(n.Schema, g.Transition)
				switch {
				case g.Untranslatable && err == nil:
					report("%s %s: Rust cannot translate the guard, Go writes %q", r.Net, g.Transition, c)
				case !g.Untranslatable && err != nil:
					report("%s %s: Go cannot translate the guard: %v", r.Net, g.Transition, err)
				case err == nil && (ok != (g.CEL != nil) || (ok && *g.CEL != c)):
					report("%s %s: guard CEL differs\n  rust %v\n  go   %q", r.Net, g.Transition, deref(g.CEL), c)
				}
				a, ok, err := cel.ActionAccessCEL(n.Schema, g.Transition)
				if err != nil || ok != (g.AccessCEL != nil) || (ok && *g.AccessCEL != a) {
					report("%s %s: access CEL differs\n  rust %v\n  go   %q (%v)", r.Net, g.Transition, deref(g.AccessCEL), a, err)
				}
			}
		case "firing":
			firings++
			n := nets[r.Net]
			if n == nil {
				fmt.Fprintf(os.Stderr, "celdiff: firing before its net %s\n", r.Net)
				os.Exit(2)
			}
			b, err := cel.ParseBindings(r.Bindings)
			if err != nil {
				var loose map[string]any
				if json.Unmarshal(r.Bindings, &loose) != nil {
					report("%s seed %d step %d: bindings: %v", r.Net, r.Seed, r.Step, err)
					continue
				}
				b = cel.Bindings(loose)
			}
			in, err1 := cel.ParseMarking(r.MarkingIn)
			out, err2 := cel.ParseMarking(r.MarkingOut)
			if err1 != nil || err2 != nil {
				report("%s seed %d step %d: markings: %v %v", r.Net, r.Seed, r.Step, err1, err2)
				continue
			}
			got := verdict{Valid: true}
			if err := cel.ValidateFiring(n, in, r.Transition, b, out); err != nil {
				var vi *cel.Violation
				if !errors.As(err, &vi) {
					report("%s seed %d step %d %s: %v", r.Net, r.Seed, r.Step, r.Transition, err)
					continue
				}
				got = verdict{Violation: string(vi.Kind), At: vi.Place, Error: vi.CustomError}
			}
			if got != r.Verdict {
				report("%s seed %d step %d %s: rust %+v, go %+v", r.Net, r.Seed, r.Step, r.Transition, r.Verdict, got)
			}
		default:
			fmt.Fprintf(os.Stderr, "celdiff: unknown record kind %q\n", r.Kind)
			os.Exit(2)
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "celdiff:", err)
		os.Exit(2)
	}
	fmt.Printf("celdiff: %d nets, %d guards, %d firings, %d differences\n", len(nets), guards, firings, diffs)
	if firings == 0 || diffs > 0 {
		os.Exit(1)
	}
}

func deref(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
