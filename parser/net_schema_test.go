package parser

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/pflow-xyz/go-pflow/petri"
	"github.com/pflow-xyz/go-pflow/reachability"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The JSON Schema for a net document, https://pflow.xyz/schema/net.json, is
// written in pflow-xyz (internal/netschema). This package's reader and writer
// are held to a vendored copy and to the shared vectors beside it; LOCK pins
// both by sha256. To update: copy both files from pflow-xyz, rewrite LOCK, and
// make these tests pass without editing either file.

const netSchemaDir = "testdata/net-schema"

const netSchemaURL = "https://pflow.xyz/schema/net.json"

func TestNetSchemaVendoredCopyMatchesLock(t *testing.T) {
	lock, err := os.ReadFile(filepath.Join(netSchemaDir, "LOCK"))
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, line := range strings.Split(string(lock), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if len(f) < 2 {
			t.Fatalf("LOCK: bad row %q", line)
		}
		raw, err := os.ReadFile(filepath.Join(netSchemaDir, f[1]))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != f[0] {
			t.Errorf("%s: sha256 %s, LOCK says %s. Do not edit a vendored file: change it in pflow-xyz and copy it", f[1], got, f[0])
		}
		rows++
	}
	if rows != 2 {
		t.Errorf("LOCK pins %d files, want 2 (net.schema.json, cases.json)", rows)
	}
}

func compileNetSchema(t *testing.T) (*jsonschema.Schema, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(netSchemaDir, "net.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource(netSchemaURL, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(netSchemaURL)
	if err != nil {
		t.Fatal(err)
	}
	return s, doc.(map[string]any)
}

// validate checks v the way a client of the schema would: as decoded JSON.
func validate(s *jsonschema.Schema, raw []byte) error {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// TestNetSchemaVectors replays the shared vectors: the schema's verdict on each,
// and, for every net the schema accepts, that FromJSON reads it (or refuses it,
// where the vector says "reader": false) and that what ToJSON writes back is
// itself valid.
func TestNetSchemaVectors(t *testing.T) {
	s, _ := compileNetSchema(t)
	raw, err := os.ReadFile(filepath.Join(netSchemaDir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Name   string          `json:"name"`
			Schema bool            `json:"schema"`
			Reader *bool           `json:"reader"`
			Doc    json.RawMessage `json:"doc"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no vectors")
	}
	for _, c := range f.Cases {
		err := validate(s, c.Doc)
		if got := err == nil; got != c.Schema {
			t.Errorf("%s: schema says valid=%v, the vector says %v (%v)", c.Name, got, c.Schema, err)
		}
		if !c.Schema {
			continue
		}
		net, err := FromJSON(c.Doc)
		if c.Reader != nil && !*c.Reader {
			if err == nil {
				t.Errorf("%s: FromJSON reads a net the vector says it refuses", c.Name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: the schema accepts it, FromJSON refuses it: %v", c.Name, err)
			continue
		}
		out, err := ToJSON(net)
		if err != nil {
			t.Fatalf("%s: ToJSON: %v", c.Name, err)
		}
		if err := validate(s, out); err != nil {
			t.Errorf("%s: ToJSON writes a net the schema refuses: %v\n%s", c.Name, err, out)
		}
	}
}

// TestNetSchemaFiringVectors replays the vectors' firing sequences through both
// of go-pflow's firing rules: metamodel's, on the converted model, and the
// reachability graph's, on the unfolded net. pflow-xyz replays them through
// public/petri-sim.js and pflow-rs through its own rule.
func TestNetSchemaFiringVectors(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(netSchemaDir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Name  string          `json:"name"`
			Doc   json.RawMessage `json:"doc"`
			Fires []struct {
				Transition string           `json:"transition"`
				Marking    map[string][]int `json:"marking"`
			} `json:"fires"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	fired := 0
	for _, c := range f.Cases {
		if c.Fires == nil {
			continue
		}
		model, modelColors, err := ModelFromJSON(c.Doc)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		net, err := FromJSON(c.Doc)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		unfolded, netColors := net.ExpandColors()
		start := reachability.Marking{}
		for id, p := range unfolded.Places {
			start[id] = int(p.GetTokenCount())
		}
		graph := reachability.NewGraph(unfolded, start)

		engines := []struct {
			name   string
			colors *petri.ColorMap
			mk     map[string]int
			fire   func(string, map[string]int) map[string]int // nil when not enabled
		}{
			{"metamodel", modelColors, model.InitialMarking(), func(tr string, mk map[string]int) map[string]int {
				if !model.Enabled(tr, mk) {
					return nil
				}
				return model.Fire(tr, mk)
			}},
			{"reachability", netColors, start, func(tr string, mk map[string]int) map[string]int {
				return graph.Fire(mk, tr)
			}},
		}
		for _, e := range engines {
			for i, step := range c.Fires {
				fired++
				next := e.fire(step.Transition, e.mk)
				if (next != nil) != (step.Marking != nil) {
					t.Errorf("%s: %s: step %d: enabled = %v, the vector says %v", c.Name, e.name, i, next != nil, step.Marking != nil)
					break
				}
				if next == nil {
					continue
				}
				e.mk = next
				seen := 0
				for place, tokens := range step.Marking {
					for k, id := range colorPlaces(e.colors, place, len(tokens)) {
						// ModelFromJSON drops a color copy no arc touches.
						got, kept := next[id]
						if !kept {
							continue
						}
						seen++
						if got != tokens[k] {
							t.Errorf("%s: %s: step %d: %s holds %d, the vector says %d", c.Name, e.name, i, id, got, tokens[k])
						}
					}
				}
				if seen != len(next) {
					t.Errorf("%s: %s: step %d: the vector names %d of %d places", c.Name, e.name, i, seen, len(next))
				}
			}
		}
	}
	if fired == 0 {
		t.Fatal("no firing vectors")
	}
}

// colorPlaces is the ids a place's n color components unfold to.
func colorPlaces(cm *petri.ColorMap, place string, n int) []string {
	if cm == nil {
		return []string{place}
	}
	return cm.Expanded[place][:n]
}

// schemaKeys is the property names the schema allows on a net and on its parts.
func schemaKeys(t *testing.T, doc map[string]any) map[string]map[string]bool {
	t.Helper()
	keys := func(o any) map[string]bool {
		props, _ := o.(map[string]any)["properties"].(map[string]any)
		out := map[string]bool{}
		for k := range props {
			out[k] = true
		}
		return out
	}
	defs := doc["$defs"].(map[string]any)
	return map[string]map[string]bool{
		"net":        keys(doc),
		"Place":      keys(defs["Place"]),
		"Transition": keys(defs["Transition"]),
		"Arc":        keys(defs["Arc"]),
	}
}

// TestNetSchemaReaderVocabulary keeps json.go from reading or writing a key the
// schema does not have. It reads the source: every string-literal index on the
// maps FromJSON reads and ToJSON fills must be a property of the matching part.
// A new map variable with a string-literal index fails until it is added below.
func TestNetSchemaReaderVocabulary(t *testing.T) {
	_, doc := compileNetSchema(t)
	allowed := schemaKeys(t, doc)
	part := map[string]string{
		"m": "net", "result": "net",
		"pmap": "Place", "pdata": "Place",
		"tmap": "Transition", "tdata": "Transition",
		"amap": "Arc", "adata": "Arc",
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "json.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		ix, ok := n.(*ast.IndexExpr)
		if !ok {
			return true
		}
		lit, ok := ix.Index.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		key, _ := strconv.Unquote(lit.Value)
		id, ok := ix.X.(*ast.Ident)
		if !ok {
			t.Errorf("%s: index %q on an expression this test does not map to a part", fset.Position(ix.Pos()), key)
			return true
		}
		p, ok := part[id.Name]
		if !ok {
			t.Errorf("%s: %s[%q]: map %s to a part of the net in this test", fset.Position(ix.Pos()), id.Name, key, id.Name)
			return true
		}
		seen[p+"."+key] = true
		if !allowed[p][key] {
			t.Errorf("%s: json.go uses %q on a %s, which https://pflow.xyz/schema/net.json does not have", fset.Position(ix.Pos()), key, p)
		}
		return true
	})
	// The other way: every key the schema has that json.go neither reads nor
	// writes is named here, so a key added to the schema fails this test until
	// someone decides whether go-pflow reads it.
	ignored := map[string][]string{
		"net":        {"@context", "@id", "@type", "@version", "author", "description", "goals", "name", "parents", "views"},
		"Place":      {"@type", "description", "offset"},
		"Transition": {"@type", "description", "offset", "rate"},
		"Arc":        {"@type"},
	}
	for p, keys := range allowed {
		var got []string
		for k := range keys {
			if !seen[p+"."+k] {
				got = append(got, k)
			}
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(ignored[p], ",") {
			t.Errorf("%s: the schema keys json.go does not use are %v; this test lists %v", p, got, ignored[p])
		}
	}
}

// isNetShaped: an object with places and transitions as objects and an arcs key.
func isNetShaped(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, p := m["places"].(map[string]any)
	_, tr := m["transitions"].(map[string]any)
	_, a := m["arcs"]
	return p && tr && a
}

type foundNet struct {
	file, ptr string
	doc       any
}

func findNets(file, ptr string, v any, out *[]foundNet) {
	if isNetShaped(v) {
		*out = append(*out, foundNet{file, ptr, v})
		return
	}
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			findNets(file, ptr+"/"+k, x[k], out)
		}
	case []any:
		for i, e := range x {
			findNets(file, fmt.Sprintf("%s/%d", ptr, i), e, out)
		}
	}
}

// notANetDocument: net-shaped objects that are not net documents.
func notANetDocument(f foundNet) bool {
	switch {
	// The vectors, valid and invalid on purpose (TestNetSchemaVectors).
	case strings.HasPrefix(f.file, "parser/testdata/net-schema/"):
		return true
	// The parsed and unfolded forms beside each editor-shape golden's input.
	case strings.HasPrefix(f.file, "parser/testdata/editor-shape/") && (f.ptr == "/parsed" || f.ptr == "/expanded"):
		return true
	// A JSON Schema whose properties object happens to have these keys.
	case f.file == "schema/results.schema.json":
		return true
	}
	return false
}

// TestNetSchemaEveryNetInTheRepository: every net document in go-pflow's JSON
// and JSON-LD files validates, and so does what ToJSON writes for it.
func TestNetSchemaEveryNetInTheRepository(t *testing.T) {
	if os.Getenv("TEST_SRCDIR") != "" {
		t.Skip("walks the whole source tree, which a Bazel sandbox does not hold; go test (CI's test jobs) runs it")
	}
	s, _ := compileNetSchema(t)
	root := ".."
	var nets []foundNet
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(rel, "bazel-")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".json") && !strings.HasSuffix(rel, ".jsonld") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return nil
		}
		findNets(rel, "", v, &nets)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, f := range nets {
		if notANetDocument(f) {
			continue
		}
		checked++
		raw, _ := json.Marshal(f.doc)
		if err := validate(s, raw); err != nil {
			t.Errorf("%s#%s does not validate: %v", f.file, f.ptr, err)
			continue
		}
		net, err := FromJSON(raw)
		if err != nil {
			t.Errorf("%s#%s: FromJSON: %v", f.file, f.ptr, err)
			continue
		}
		out, _ := ToJSON(net)
		if err := validate(s, out); err != nil {
			t.Errorf("%s#%s: ToJSON writes a net the schema refuses: %v", f.file, f.ptr, err)
		}
	}
	if checked < 20 {
		t.Errorf("checked only %d nets; the walk is broken", checked)
	}
	t.Logf("%d nets validate, and so does ToJSON's rewrite of each", checked)
}
