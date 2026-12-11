package lineage

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/pflow-xyz/go-pflow/composite"
)

const (
	mCID  = "zb2rhkZx5wMs1MYjM4VfBLYW3JNtmrR8BqrAHcG9RxgPTyQSc"
	p1CID = "zb2rhe5P4gXftAwvA4eXQ5HJwsER2owDyS9sKaQRRVQPn93bA"
)

type vectorFile struct {
	Version             int      `json:"version"`
	DefaultSignedFields []string `json:"defaultSignedFields"`
	Vectors             []struct {
		Name           string          `json:"name"`
		Input          json.RawMessage `json:"input"`
		Normalized     json.RawMessage `json:"normalized"`
		SigningPayload string          `json:"signingPayload"`
		Error          string          `json:"error"`
	} `json:"vectors"`
}

func jsonValue(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	return v
}

// TestVectors runs the shared conformance vectors, the contract with
// pflow-xyz and pflow-rs.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/record-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vf vectorFile
	if err := json.Unmarshal(raw, &vf); err != nil {
		t.Fatal(err)
	}
	if vf.Version != 1 {
		t.Fatalf("vectors version %d, want 1", vf.Version)
	}
	if !reflect.DeepEqual(vf.DefaultSignedFields, DefaultSignedFields) {
		t.Fatalf("defaultSignedFields %v, DefaultSignedFields %v", vf.DefaultSignedFields, DefaultSignedFields)
	}
	if len(vf.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range vf.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			r, err := Parse(v.Input)
			if v.Error != "" {
				var fe *FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("want a refusal on %q, got %v", v.Error, err)
				}
				if fe.Field != v.Error {
					t.Fatalf("refused on %q (%v), want %q", fe.Field, fe, v.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			out, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := jsonValue(t, out), jsonValue(t, v.Normalized); !reflect.DeepEqual(got, want) {
				t.Fatalf("normalized\n got %s\nwant %s", out, v.Normalized)
			}
			p, err := SigningPayload(r)
			if err != nil {
				t.Fatal(err)
			}
			if string(p) != v.SigningPayload {
				t.Fatalf("signing payload\n got %s\nwant %s", p, v.SigningPayload)
			}
			// normalising is idempotent: the written record reads back to itself
			r2, err := Parse(out)
			if err != nil {
				t.Fatalf("re-read: %v", err)
			}
			out2, _ := json.Marshal(r2)
			if !bytes.Equal(out, out2) {
				t.Fatalf("not idempotent\n%s\n%s", out, out2)
			}
		})
	}
}

func TestUnknownKeysRoundTrip(t *testing.T) {
	in := `{"modelCID":"` + mCID + `","x-tool":{"b":[1,2.5,"<&>"],"a":null},"zeta":true,
		"derivedFrom":[{"cid":"` + p1CID + `","kind":"fork","weight":0.5}],
		"marks":[{"target":"p1","targetKind":"place","note":"n","colour":"red"}],
		"signature":{"sig":"0x01","signedFields":["modelCID","x-tool"],"nonce":7}}`
	r, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(r)
	got := jsonValue(t, out).(map[string]any)
	want := jsonValue(t, []byte(in)).(map[string]any)
	want["@context"], want["@type"], want["license"], want["visibility"] = Context, RecordType, LicenseCC0, VisibilityPublic
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip\n got %s\nwant %v", out, want)
	}
	// the record's own writer does not HTML-escape (json.Marshal re-escapes
	// any Marshaler's output, to the same JSON value)
	own, _ := r.MarshalJSON()
	if !strings.Contains(string(own), `"<&>"`) {
		t.Errorf("HTML-escaped on write: %s", own)
	}
	// an unknown key is signed only when named
	p, err := SigningPayload(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"modelCID":"` + mCID + `","x-tool":{"a":null,"b":[1,2.5,"<&>"]}}`; string(p) != want {
		t.Fatalf("payload\n got %s\nwant %s", p, want)
	}
	r.Signature = nil
	p, _ = SigningPayload(r)
	if strings.Contains(string(p), "x-tool") || strings.Contains(string(p), "zeta") {
		t.Fatalf("unnamed unknown key signed: %s", p)
	}
}

func TestEmptyIsAbsent(t *testing.T) {
	// an empty free-text field or list reads as absent and is not written,
	// nor are empty signature strings
	in := `{"modelCID":"` + mCID + `","madeWith":"","author":"","judgedBy":"","derivedFrom":[],"marks":[],
		"signature":{"@type":"","sig":"0x01"}}`
	r, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if r.DerivedFrom != nil || r.Marks != nil {
		t.Errorf("empty lists kept: %#v %#v", r.DerivedFrom, r.Marks)
	}
	out, _ := json.Marshal(r)
	for _, k := range []string{"madeWith", "author", "judgedBy", "derivedFrom", "marks", "verdict"} {
		if strings.Contains(string(out), `"`+k+`"`) {
			t.Errorf("empty %s written: %s", k, out)
		}
	}
	if strings.Contains(string(out), `"@type":""`) {
		t.Errorf("empty signature @type written: %s", out)
	}
}

func TestEmptySignedFieldsRefused(t *testing.T) {
	_, err := Parse([]byte(`{"modelCID":"` + mCID + `","signature":{"signedFields":[]}}`))
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "signature" {
		t.Fatalf("got %v, want a refusal on signature", err)
	}
	// a hand-built record is held to the same rule
	r := &Record{ModelCID: mCID, Signature: &Signature{SignedFields: []string{}}}
	if err := r.Validate(); !errors.As(err, &fe) || fe.Field != "signature" {
		t.Fatalf("Validate: %v", err)
	}
}

func TestContextKept(t *testing.T) {
	r, err := Parse([]byte(`{"@context":{"@vocab":"https://pflow.xyz/schema#"},"modelCID":"` + mCID + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := r.MarshalJSON()
	if !strings.HasPrefix(string(out), `{"@context":{"@vocab":"https://pflow.xyz/schema#"},"@type":"ModelRecord"`) {
		t.Fatalf("own @context not kept: %s", out)
	}
	if _, err := Parse([]byte(`{"@context":null,"modelCID":"` + mCID + `"}`)); err == nil {
		t.Fatal("a null @context accepted")
	}
}

func TestRefusals(t *testing.T) {
	long := strings.Repeat("é", MaxMadeWith+1)
	for _, c := range []struct{ in, field string }{
		{`[]`, "record"},
		{`{"modelCID":"` + mCID + `","@type":"PetriNet"}`, "@type"},
		{`{"modelCID":7}`, "modelCID"},
		{`{"modelCID":null}`, "modelCID"},
		{`{"modelCID":"` + mCID + `","model":[1]}`, "model"},
		{`{"modelCID":"` + mCID + `","derivedFrom":{"cid":"x"}}`, "derivedFrom"},
		{`{"modelCID":"` + mCID + `","derivedFrom":[{"cid":"bad","kind":"fork"}]}`, "derivedFrom"},
		{`{"modelCID":"` + mCID + `","derivedFrom":[{"cid":"` + p1CID + `"}]}`, "kind"},
		{`{"modelCID":"` + mCID + `","derivedFrom":[{"cid":"` + p1CID + `","kind":"Fork"}]}`, "kind"},
		{`{"modelCID":"` + mCID + `","madeWith":"` + long + `"}`, "madeWith"},
		{`{"modelCID":"` + mCID + `","license":"CC0"}`, "license"},
		{`{"modelCID":"` + mCID + `","license":"cc-by"}`, "license"},
		{`{"modelCID":"` + mCID + `","license":""}`, "license"},
		{`{"modelCID":"` + mCID + `","marks":[{"target":"","targetKind":"place","note":"n"}]}`, "target"},
		{`{"modelCID":"` + mCID + `","marks":[{"target":"p","targetKind":"place","note":""}]}`, "note"},
		{`{"modelCID":"` + mCID + `","marks":[{"target":"p","targetKind":"place","note":"` + strings.Repeat("x", MaxMarkNote+1) + `"}]}`, "note"},
		{`{"modelCID":"` + mCID + `","signature":{"signedFields":"modelCID"}}`, "signedFields"},
		{`{"modelCID":"` + mCID + `","signature":{"sig":5}}`, "signature"},
		{`{"modelCID":"` + mCID + `","signature":{"signedFields":[]}}`, "signature"},
		{`{"modelCID":"` + mCID + `","verdict":""}`, "verdict"},
		{`{"modelCID":"` + mCID + `","visibility":""}`, "visibility"},
		{`{"modelCID":"` + mCID + `","author":null}`, "author"},
		{`{"modelCID":"` + mCID + `","derivedFrom":[{"cid":"` + p1CID + `","kind":"fork","note":null}]}`, "note"},
	} {
		_, err := Parse([]byte(c.in))
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%.80s: got %v, want a refusal on %q", c.in, err, c.field)
		}
	}
	// the limits are inclusive, in code points
	if _, err := Parse([]byte(`{"modelCID":"` + mCID + `","madeWith":"` + strings.Repeat("é", MaxMadeWith) + `"}`)); err != nil {
		t.Errorf("200 characters refused: %v", err)
	}
}

func TestEmptyLicenseIsRefusedNotDefaulted(t *testing.T) {
	// covered in TestRefusals; this pins the reason: "" was read, so it is not
	// absent, and the default applies only to an absent licence
	_, err := Parse([]byte(`{"modelCID":"` + mCID + `","license":""}`))
	if err == nil {
		t.Fatal("an empty licence was accepted")
	}
}

func TestFork(t *testing.T) {
	r := Fork(p1CID, nil, "hand", "github:example")
	if r.License != LicenseCC0 || r.Visibility != VisibilityPublic {
		t.Fatalf("fork of nothing: %s %s", r.License, r.Visibility)
	}
	if r.ModelCID != "" {
		t.Fatalf("ModelCID filled: %q", r.ModelCID)
	}
	if len(r.DerivedFrom) != 1 || r.DerivedFrom[0].CID != p1CID || r.DerivedFrom[0].Kind != KindFork {
		t.Fatalf("derivedFrom %+v", r.DerivedFrom)
	}
	r.ModelCID = mCID
	if err := r.Validate(); err != nil {
		t.Fatalf("a filled fork does not validate: %v", err)
	}
	out, _ := json.Marshal(r)
	want := `{"@context":"https://pflow.xyz/schema","@type":"ModelRecord","modelCID":"` + mCID + `","derivedFrom":[{"cid":"` + p1CID + `","kind":"fork"}],"madeWith":"hand","license":"CC0-1.0","visibility":"public","author":"github:example"}`
	if string(out) != want {
		t.Fatalf("fork\n got %s\nwant %s", out, want)
	}

	parent := &Record{ModelCID: p1CID, License: LicenseCCBY, Visibility: VisibilityPrivate}
	r = Fork(p1CID, parent, "mcp", "")
	if r.License != LicenseCCBY || r.Visibility != VisibilityPrivate {
		t.Fatalf("not inherited: %s %s", r.License, r.Visibility)
	}
	if r.Author != "" {
		t.Fatalf("author %q", r.Author)
	}
	// a parent with no licence set has the default
	r = Fork(p1CID, &Record{ModelCID: p1CID}, "hand", "")
	if r.License != LicenseCC0 || r.Visibility != VisibilityPublic {
		t.Fatalf("default not inherited: %s %s", r.License, r.Visibility)
	}
}

func TestForkWarnings(t *testing.T) {
	for _, c := range []struct {
		parent *Record
		want   []string
	}{
		{nil, nil},
		{&Record{}, nil},
		{&Record{License: LicenseCC0}, nil},
		{&Record{License: LicenseCCBY}, []string{WarnForkCCBY}},
		{&Record{License: LicenseAllRightsReserved}, []string{WarnForkAllRightsReserved}},
	} {
		if got := ForkWarnings(c.parent); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.parent, got, c.want)
		}
	}
	if WarnForkAllRightsReserved != "its author has not granted reuse, so this fork may not be shared or published without their permission" ||
		WarnForkCCBY != "a fork of a CC BY 4.0 model must credit its author" {
		t.Error("warning text changed: it is shared with the other implementations")
	}
}

func TestLicenseURL(t *testing.T) {
	for id, want := range map[string]string{
		LicenseCC0:               "https://creativecommons.org/publicdomain/zero/1.0/",
		"":                       "",
		"cc0":                    "",
		LicenseCCBY:              "https://creativecommons.org/licenses/by/4.0/",
		LicenseAllRightsReserved: "",
		"unlicensed":             "",
	} {
		if got := LicenseURL(id); got != want {
			t.Errorf("LicenseURL(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestStorableOnServer(t *testing.T) {
	for _, c := range []struct {
		r    Record
		want error
	}{
		{Record{}, nil},
		{Record{License: LicenseCCBY}, nil},
		{Record{License: LicenseAllRightsReserved}, ErrNotCreativeCommons},
		{Record{Visibility: VisibilityPrivate}, ErrPrivate},
		{Record{Visibility: VisibilityPrivate, License: LicenseAllRightsReserved}, ErrPrivate},
	} {
		if got := c.r.StorableOnServer(); got != c.want {
			t.Errorf("%s/%s: %v, want %v", c.r.License, c.r.Visibility, got, c.want)
		}
	}
	if ErrPrivate.Error() != "it is private: private models are never stored or shared" ||
		ErrNotCreativeCommons.Error() != "pflow.xyz stores only Creative Commons models (CC0 1.0 or CC BY 4.0)" {
		t.Error("refusal text changed: it is shared with the other implementations")
	}
}

func TestProvEmbed(t *testing.T) {
	r, err := Parse([]byte(`{"modelCID":"` + mCID + `","license":"CC-BY-4.0","derivedFrom":[{"cid":"` + p1CID + `","kind":"merge"},{"cid":"zb2rhk6GMPQF3hfzwXTaNYFLKomMKeJQkTxCTwELbJm38vrJk","kind":"cross"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(ProvEmbed(r, "https://pflow.xyz/"))
	want := `{"license":"https://creativecommons.org/licenses/by/4.0/","prov:wasDerivedFrom":[{"@id":"https://pflow.xyz/o/` + p1CID + `"},{"@id":"https://pflow.xyz/o/zb2rhk6GMPQF3hfzwXTaNYFLKomMKeJQkTxCTwELbJm38vrJk"}]}`
	if string(got) != want {
		t.Fatalf("embed\n got %s\nwant %s", got, want)
	}
	// no parents, all rights reserved: nothing to add
	r, _ = Parse([]byte(`{"modelCID":"` + mCID + `","license":"all-rights-reserved"}`))
	if e := ProvEmbed(r, ""); len(e) != 0 {
		t.Fatalf("embed %v, want empty", e)
	}
	// the default licence, the default base
	r, _ = Parse([]byte(`{"modelCID":"` + mCID + `","derivedFrom":[{"cid":"` + p1CID + `","kind":"fork"}]}`))
	got, _ = json.Marshal(ProvEmbed(r, ""))
	want = `{"license":"https://creativecommons.org/publicdomain/zero/1.0/","prov:wasDerivedFrom":[{"@id":"https://pflow.xyz/o/` + p1CID + `"}]}`
	if string(got) != want {
		t.Fatalf("embed\n got %s\nwant %s", got, want)
	}
}

func TestCanonicalize(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// keys by UTF-16 code units: U+1F600 (surrogates D83D DE00) sorts
		// before U+FB01 (FB01), though its code point is larger
		{`{"ﬁ":1,"😀":2,"a":3,"B":4,"":5}`, `{"":5,"B":4,"a":3,"😀":2,"ﬁ":1}`},
		// non-ASCII literal; control characters escaped, lower-case hex
		{`"é\u0001\u001f\b\t\n\f\r\"\\/"`, `"é\u0001\u001f\b\t\n\f\r\"\\/"`},
		// no HTML escaping; U+2028, U+2029 and DEL literal
		{`"<a&b>  \u007f"`, "\"<a&b>  \u007f\""},
		// compact, nested, order of arrays kept
		{` { "b" : [ 3 , { "d" : true , "c" : null } ] , "a" : false } `, `{"a":false,"b":[3,{"c":null,"d":true}]}`},
		// numbers as ECMAScript writes them
		{`[0,-0,1,-1,1.5,1e2,100.0,0.000001,1e-7,1e21,1e20,123456789012345678901,0.1,1.7976931348623157e308,5e-324,-2.5e-8,3.0e10]`,
			`[0,0,1,-1,1.5,100,100,0.000001,1e-7,1e+21,100000000000000000000,123456789012345680000,0.1,1.7976931348623157e+308,5e-324,-2.5e-8,30000000000]`},
	} {
		got, err := CanonicalizeJSON([]byte(c.in))
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if string(got) != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
	if _, err := CanonicalizeJSON([]byte(`{} {}`)); err == nil {
		t.Error("trailing data accepted")
	}
}

// TestCheckModelCID seals a real net: pflow-xyz's parity fixture
// null-before-value.jsonld, whose CID its json-gold sealer computes (the same
// document and CID composite's own test pins).
func TestCheckModelCID(t *testing.T) {
	if composite.SealVersion < 2 {
		t.Skip("sealer predates the fixture")
	}
	net := `{"@context":"https://pflow.xyz/schema","@type":"PetriNet","@version":"1.1",
		"name":"Two colours, one capped",
		"token":["https://pflow.xyz/tokens/red","https://pflow.xyz/tokens/blue"],
		"places":{"p":{"@type":"Place","initial":[0,0],"capacity":[null,3],"x":100,"y":100}},
		"transitions":{"t":{"@type":"Transition","x":200,"y":100}},
		"arcs":[{"@type":"Arrow","source":"t","target":"p","weight":[0,1],"inhibitTransition":false}]}`
	const cid = "z4EBG9jFshwdkWcoLpyugYmXfK7ZJyNv1jQTXwCzTfC6kgaSEbc"
	r, err := Parse([]byte(`{"modelCID":"` + cid + `","model":` + net + `}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckModelCID(r); err != nil {
		t.Fatalf("the net's own CID refused: %v", err)
	}
	// the model travels with the record unchanged
	out, _ := json.Marshal(r)
	r2, _ := Parse(out)
	if err := CheckModelCID(r2); err != nil {
		t.Fatalf("after a round trip: %v", err)
	}
	r.ModelCID = mCID
	var fe *FieldError
	if err := CheckModelCID(r); !errors.As(err, &fe) || fe.Field != "modelCID" {
		t.Fatalf("a wrong modelCID: %v", err)
	}
	if err := CheckModelCID(&Record{ModelCID: mCID}); err != nil {
		t.Fatalf("no model: %v", err)
	}
}
