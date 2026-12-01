// Command vectorsplit writes one net's slice of the CEL conformance vectors
// (cel/testdata/conformance.json) per output file, for Bazel's per-net test
// targets (cel/conformance.bzl):
//
//	vectorsplit -in conformance.json pflow/ERC20=out/pflow_ERC20.json ...
//
// A slice holds the file's version, that one net, the guards, initial
// markings, firings, invariants and traces whose "net" is that net, and (version
// 6) the net's trace_bounds: the shared domains and that net's graphs and
// refuted invariants. Nothing else goes in (not the file's "about"), so a slice
// changes only when its own net's vectors do, and Bazel re-runs only that
// net's test. It is written as pflow-rs's conformance_split writes it, sorted
// keys, two-space indent.
//
// It fails unless the nets named on the command line are exactly the nets in
// the file: a net added to conformance.json without a Bazel target, or a
// target whose net is gone, breaks the build instead of going untested.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	in := flag.String("in", "", "conformance.json to split")
	flag.Parse()
	if err := run(*in, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "vectorsplit:", err)
		os.Exit(1)
	}
}

func run(in string, specs []string) error {
	if in == "" || len(specs) == 0 {
		return fmt.Errorf("usage: vectorsplit -in FILE NET=OUT...")
	}
	data, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	outs := make(map[string]string, len(specs))
	for _, s := range specs {
		net, out, ok := strings.Cut(s, "=")
		if !ok || net == "" || out == "" {
			return fmt.Errorf("bad argument %q: want NET=OUT", s)
		}
		if _, dup := outs[net]; dup {
			return fmt.Errorf("net %q named twice", net)
		}
		outs[net] = out
	}
	slices, err := Split(data, keys(outs))
	if err != nil {
		return err
	}
	for net, out := range outs {
		if err := os.WriteFile(out, slices[net], 0o644); err != nil {
			return err
		}
	}
	return nil
}

func keys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}
