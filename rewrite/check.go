package rewrite

import (
	"sort"

	"github.com/pflow-xyz/go-pflow/petri"
	"github.com/pflow-xyz/go-pflow/reachability"
)

// Verdicts of CheckRewrite.
const (
	// Bisimilar: both reachability graphs were explored in full and the
	// projection onto the original places is a bijection between their
	// states that matches every edge, transition label included.
	Bisimilar = "bisimilar"
	// Differ: a counterexample was found; Counterexample replays it.
	Differ = "differ"
	// Inconclusive: a search stopped at maxStates (or at the engine's token
	// limit) before the graphs could be compared in full.
	Inconclusive = "inconclusive"
)

// Check is CheckRewrite's answer.
type Check struct {
	Verdict         string          `json:"verdict"`
	OriginalStates  int             `json:"original_states"`
	RewrittenStates int             `json:"rewritten_states"`
	OriginalEdges   int             `json:"original_edges"`
	RewrittenEdges  int             `json:"rewritten_edges"`
	MaxStates       int             `json:"max_states"`
	Counterexample  *Counterexample `json:"counterexample,omitempty"`
	Note            string          `json:"note,omitempty"`
}

// Counterexample is where the two nets part: Path fires in both nets from
// their initial markings and reaches Marking (the original's, and the
// rewritten one's projected onto the original places) where they disagree.
type Counterexample struct {
	Path    []string       `json:"path"`
	Marking map[string]int `json:"marking"`
	Reason  string         `json:"reason"`
	// For enabling: the transitions enabled in one net and not the other.
	OnlyOriginal  []string `json:"only_original,omitempty"`
	OnlyRewritten []string `json:"only_rewritten,omitempty"`
	// For an effect: the transition and the two markings it leads to
	// (the rewritten one projected onto the original places).
	Transition string         `json:"transition,omitempty"`
	Original   map[string]int `json:"original,omitempty"`
	Rewritten  map[string]int `json:"rewritten,omitempty"`
}

// DefaultMaxStates is CheckRewrite's state budget when maxStates <= 0.
const DefaultMaxStates = 20000

// CheckRewrite checks that rewritten behaves exactly as orig: it builds both
// reachability graphs with go-pflow's engine, projects every rewritten
// marking onto the original places, and confirms the projection is a
// bijection between the reachable states that matches the graphs edge for
// edge with the same transition labels — a strong bisimulation, and in fact
// an isomorphism, of the two labelled transition systems. A difference comes
// back as a replayable counterexample. Either search stopping at maxStates
// makes the answer Inconclusive: a partial graph proves nothing.
func CheckRewrite(orig, rewritten *petri.PetriNet, maxStates int) *Check {
	if maxStates <= 0 {
		maxStates = DefaultMaxStates
	}
	ro := reachability.NewAnalyzer(orig).WithMaxStates(maxStates).BuildGraph()
	rr := reachability.NewAnalyzer(rewritten).WithMaxStates(maxStates).BuildGraph()
	c := &Check{
		OriginalStates: ro.Graph.StateCount(), RewrittenStates: rr.Graph.StateCount(),
		OriginalEdges: ro.Graph.EdgeCount(), RewrittenEdges: rr.Graph.EdgeCount(),
		MaxStates: maxStates,
	}
	if ro.Truncated || rr.Truncated {
		c.Verdict = Inconclusive
		c.Note = "a search stopped before the end (original: " + orNone(ro.TruncateMsg) + "; rewritten: " + orNone(rr.TruncateMsg) + "): raise max_states"
		return c
	}

	places := make([]string, 0, len(orig.Places))
	for p := range orig.Places {
		places = append(places, p)
	}
	sort.Strings(places)
	project := func(m reachability.Marking) map[string]int {
		out := make(map[string]int, len(places))
		for _, p := range places {
			out[p] = m.Get(p)
		}
		return out
	}
	same := func(a reachability.Marking, b map[string]int) bool {
		for _, p := range places {
			if a.Get(p) != b[p] {
				return false
			}
		}
		return true
	}
	differ := func(path []string, at reachability.Marking, reason string) *Check {
		c.Verdict = Differ
		c.Counterexample = &Counterexample{Path: append([]string{}, path...), Marking: project(at), Reason: reason}
		return c
	}

	o0, r0 := ro.Graph.Root, rr.Graph.Root
	if !same(o0.Marking, project(r0.Marking)) {
		cx := differ(nil, o0.Marking, "the initial markings differ on the original places")
		cx.Counterexample.Original, cx.Counterexample.Rewritten = project(o0.Marking), project(r0.Marking)
		return cx
	}
	type pair struct {
		o, r *reachability.State
		path []string
	}
	rOfO := map[string]string{o0.Hash: r0.Hash}
	oOfR := map[string]string{r0.Hash: o0.Hash}
	queue := []pair{{o0, r0, nil}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		onlyO, onlyR := setDiff(cur.o.Enabled, cur.r.Enabled), setDiff(cur.r.Enabled, cur.o.Enabled)
		if len(onlyO) > 0 || len(onlyR) > 0 {
			cx := differ(cur.path, cur.o.Marking, "different transitions are enabled")
			cx.Counterexample.OnlyOriginal, cx.Counterexample.OnlyRewritten = onlyO, onlyR
			return cx
		}
		rSucc := map[string]*reachability.State{}
		for _, e := range cur.r.Successors {
			rSucc[e.Transition] = e.To
		}
		if len(cur.o.Successors) != len(cur.r.Successors) || len(rSucc) != len(cur.r.Successors) {
			return differ(cur.path, cur.o.Marking, "a different number of edges leave this state")
		}
		for _, e := range cur.o.Successors {
			rTo, ok := rSucc[e.Transition]
			path := append(append([]string{}, cur.path...), e.Transition)
			if !ok {
				return differ(cur.path, cur.o.Marking, "no edge labelled "+e.Transition+" in the rewritten graph")
			}
			if !same(e.To.Marking, project(rTo.Marking)) {
				cx := differ(cur.path, cur.o.Marking, "the transition leads to different markings")
				cx.Counterexample.Transition = e.Transition
				cx.Counterexample.Original, cx.Counterexample.Rewritten = project(e.To.Marking), project(rTo.Marking)
				return cx
			}
			if seen, ok := oOfR[rTo.Hash]; ok {
				if seen != e.To.Hash {
					return differ(path, e.To.Marking, "one rewritten marking is paired with two original markings")
				}
				continue
			}
			if seen, ok := rOfO[e.To.Hash]; ok && seen != rTo.Hash {
				return differ(path, e.To.Marking, "two rewritten markings project to this one original marking")
			}
			oOfR[rTo.Hash], rOfO[e.To.Hash] = e.To.Hash, rTo.Hash
			queue = append(queue, pair{e.To, rTo, path})
		}
	}
	if len(rOfO) != c.OriginalStates || len(oOfR) != c.RewrittenStates || c.OriginalEdges != c.RewrittenEdges {
		c.Verdict = Differ
		c.Note = "the graphs are not the same size"
		return c
	}
	c.Verdict = Bisimilar
	return c
}

func orNone(s string) string {
	if s == "" {
		return "complete"
	}
	return s
}

// setDiff is a \ b for two sorted lists.
func setDiff(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}
