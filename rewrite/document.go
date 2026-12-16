package rewrite

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/pflow-xyz/go-pflow/composite"
	"github.com/pflow-xyz/go-pflow/parser"
	"github.com/pflow-xyz/go-pflow/petri"
)

// DocumentResult is RewriteDocument's answer: the rewritten net in the
// editor's JSON-LD, its CID, and the rewrite's mapping, report and check.
type DocumentResult struct {
	Net      map[string]any `json:"net"`
	CID      string         `json:"cid"`
	Original string         `json:"original_cid"`
	Mapping  *Mapping       `json:"mapping"`
	Report   *Report        `json:"report"`
	Check    *Check         `json:"check"`
}

// RewriteDocument rewrites a net given in pflow.xyz's JSON-LD (the editor's
// format) and checks the rewrite with CheckRewrite at maxStates.
//
// The rewritten document keeps everything the original says about its places
// and transitions (labels, rates, layout, name) and replaces its arcs: they
// are written per transition in id order (ordinary inputs, then outputs, each
// by place id), every arc as {"@type": "Arrow", source, target, weight: [w]}.
// A complement place is {"@type": "Place", initial: [k - m0], x, y}, drawn 40
// right of and below its place. The top-level @id, the original's CID, is
// dropped. A net with no read or inhibitor arc comes back unchanged.
// pflow-rs's pflow-rewrite writes the same document, byte for byte in its
// CID (testdata/golden.json).
func RewriteDocument(doc map[string]any, maxStates int) (*DocumentResult, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("rewrite: the net is not JSON: %v", err)
	}
	orig, err := parser.FromJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("rewrite: go-pflow cannot read the net: %v", err)
	}
	res, err := Rewrite(orig)
	if err != nil {
		return nil, err
	}
	out := Document(doc, res)
	cid, err := composite.Sealer(out)
	if err != nil {
		return nil, fmt.Errorf("rewrite: the rewritten net does not seal: %v", err)
	}
	origCID, _ := composite.Sealer(doc)
	return &DocumentResult{Net: out, CID: cid, Original: origCID, Mapping: res.Mapping, Report: res.Report, Check: CheckRewrite(orig, res.Net, maxStates)}, nil
}

// Document writes res as the original document rewritten (see
// RewriteDocument). The original is not modified.
func Document(orig map[string]any, res *Result) map[string]any {
	out := clone(orig)
	if !res.Report.Changed {
		return out
	}
	delete(out, "@id")
	places, _ := out["places"].(map[string]any)
	if places == nil {
		places = map[string]any{}
		out["places"] = places
	}
	for c := range res.Mapping.Complements {
		p := res.Net.Places[c]
		places[c] = map[string]any{
			"@type":   "Place",
			"initial": []any{int64(scalarOf(p.Initial))},
			"x":       number(p.X),
			"y":       number(p.Y),
		}
	}
	arcs := make([]any, 0, len(res.Net.Arcs))
	for _, a := range res.Net.Arcs {
		arc := map[string]any{"@type": "Arrow", "source": a.Source, "target": a.Target, "weight": []any{int64(scalarOf(a.Weight))}}
		if a.InhibitTransition {
			arc["inhibitTransition"] = true
		}
		arcs = append(arcs, arc)
	}
	out["arcs"] = arcs
	return out
}

func scalarOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return v[0]
}

// number writes a coordinate as an integer when it is whole, as JSON and
// every pflow reader would.
func number(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

func clone(doc map[string]any) map[string]any {
	b, _ := json.Marshal(doc)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// Net reads a JSON-LD net document with go-pflow's parser.
func Net(doc map[string]any) (*petri.PetriNet, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return parser.FromJSON(raw)
}
