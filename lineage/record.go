// Package lineage reads, checks and writes the pflow model record: the small
// JSON-LD object that sits beside a Petri net and says where the net came
// from (derivedFrom), what others may do with it (license, visibility), how a
// curator judged it (verdict, judgedBy) and what a reader noticed in it
// (marks).
//
// The record names the net by CID (modelCID) and never changes it: the net
// document, its CID and the sealing contract are untouched. Lineage, licence,
// verdicts and marks live here because a signature over the CID cannot sit
// inside what the CID hashes, and because judging a model must not make a new
// model.
//
// The contract is shared with pflow-xyz (JS) and pflow-rs (Rust):
// https://github.com/pflow-xyz/pflow-xyz/blob/main/docs/lineage.md, held to
// the conformance vectors in testdata/record-vectors.json.
package lineage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"unicode/utf8"
)

// The record's JSON-LD identity.
const (
	Context    = "https://pflow.xyz/schema"
	RecordType = "ModelRecord"
)

// Licence ids. These are exact: a reader refuses any other spelling.
const (
	LicenseCC0               = "CC0-1.0"
	LicenseCCBY              = "CC-BY-4.0"
	LicenseAllRightsReserved = "all-rights-reserved"
)

// Visibility. Visibility is not a licence: a private model never leaves the
// machine it was made on.
const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"
)

// Edge kinds of derivedFrom.
const (
	KindFork   = "fork"
	KindCross  = "cross"
	KindGraft  = "graft"
	KindRefine = "refine"
)

// Read aliases of edge kinds, rewritten to their canonical names on read.
const (
	AliasMerge   = "merge"   // read as cross
	AliasCompose = "compose" // read as graft
)

// Verdicts.
const (
	VerdictKeep = "keep"
	VerdictDrop = "drop"
	VerdictStar = "star"
)

// Kinds of a mark's target.
const (
	TargetPlace      = "place"
	TargetTransition = "transition"
)

// Limits on free text, counted in Unicode code points.
const (
	MaxMadeWith = 200
	MaxMarkNote = 2000
)

// DefaultSignedFields is the list a signature covers when its signedFields is
// absent. verdict, judgedBy and marks are not in it, so a judgement can change
// without breaking a signature.
var DefaultSignedFields = []string{"modelCID", "derivedFrom", "madeWith", "license", "visibility", "author"}

var cidPattern = regexp.MustCompile(`^z[1-9A-HJ-NP-Za-km-z]{20,100}$`)

// ValidCID reports whether s has the shape of a pflow CID.
func ValidCID(s string) bool { return cidPattern.MatchString(s) }

// FieldError is a refusal. Field names the field at fault exactly as the
// conformance vectors' "error" does (modelCID, derivedFrom, kind, license,
// visibility, verdict, targetKind, ...); Msg says why.
type FieldError struct {
	Field string
	Msg   string
}

func (e *FieldError) Error() string { return "lineage: " + e.Field + ": " + e.Msg }

func refuse(field, format string, a ...any) error {
	return &FieldError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

// Derivation is one parent of the model and the kind of edge to it.
type Derivation struct {
	CID  string `json:"cid"`
	Kind string `json:"kind"`
	Note string `json:"note,omitempty"` // "" is absent
	// Extra holds keys this version does not know, written back unchanged.
	Extra map[string]json.RawMessage `json:"-"`
}

// Mark is a human reading of the model, pinned to a place or a transition.
type Mark struct {
	Target     string `json:"target"`
	TargetKind string `json:"targetKind"`
	Note       string `json:"note"`
	// Extra holds keys this version does not know, written back unchanged.
	Extra map[string]json.RawMessage `json:"-"`
}

// Signature is the schema's Signature: a key vouching for the signed fields
// of the record. It is a claim, not proof of authorship.
type Signature struct {
	Type         string   `json:"@type,omitempty"`
	SigType      string   `json:"sigType,omitempty"`
	PublicKey    string   `json:"publicKey,omitempty"`
	Sig          string   `json:"sig,omitempty"`
	SignedFields []string `json:"signedFields,omitempty"`
	// Extra holds keys this version does not know, written back unchanged.
	Extra map[string]json.RawMessage `json:"-"`
}

// Record is the pflow model record.
//
// An empty string or an empty list is absent: an empty madeWith, author,
// judgedBy, edge note, derivedFrom or marks reads as absent and is not
// written back. An empty license, visibility or verdict that was read is
// refused rather than defaulted (to clear a verdict, leave it out).
type Record struct {
	// Context is the record's own @context, kept as it was read (a string, a
	// list, an object); empty means absent, and Context (the constant) is
	// written in its place.
	Context     json.RawMessage `json:"@context"`
	Type        string          `json:"@type"`
	ModelCID    string          `json:"modelCID"`
	Model       json.RawMessage `json:"model,omitempty"`
	DerivedFrom []Derivation    `json:"derivedFrom,omitempty"`
	MadeWith    string          `json:"madeWith,omitempty"`
	License     string          `json:"license"`
	Visibility  string          `json:"visibility"`
	Author      string          `json:"author,omitempty"`
	Verdict     string          `json:"verdict,omitempty"`
	JudgedBy    string          `json:"judgedBy,omitempty"`
	Marks       []Mark          `json:"marks,omitempty"`
	Signature   *Signature      `json:"signature,omitempty"`
	// Extra holds top-level keys this version does not know, written back
	// unchanged. They are signed only when signature.signedFields names them.
	Extra map[string]json.RawMessage `json:"-"`

	present map[string]bool // @type, license, visibility, verdict: read, possibly as ""
}

// Parse reads a record: it rewrites kind aliases (merge→cross,
// compose→graft), applies the defaults (license CC0-1.0, visibility public,
// @context and @type) and validates. A refusal is a *FieldError.
func Parse(data []byte) (*Record, error) {
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		var fe *FieldError
		if errors.As(err, &fe) {
			return nil, fe
		}
		return nil, refuse("record", "not a JSON object: %v", err)
	}
	n := r.Normalized()
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

// Normalized returns a copy with the defaults applied to absent fields
// (license CC0-1.0, visibility public, @context, @type) and kind aliases
// rewritten. Nothing else changes. It does not validate.
func (r *Record) Normalized() *Record {
	n := *r
	// a default fills an absent field; one read as "" stays "" and is refused
	if len(n.Context) == 0 {
		n.Context = json.RawMessage(`"` + Context + `"`)
	}
	if n.Type == "" && !r.present["@type"] {
		n.Type = RecordType
	}
	if n.License == "" && !r.present["license"] {
		n.License = LicenseCC0
	}
	if n.Visibility == "" && !r.present["visibility"] {
		n.Visibility = VisibilityPublic
	}
	if r.DerivedFrom != nil {
		n.DerivedFrom = make([]Derivation, len(r.DerivedFrom))
		copy(n.DerivedFrom, r.DerivedFrom)
		for i := range n.DerivedFrom {
			switch n.DerivedFrom[i].Kind {
			case AliasMerge:
				n.DerivedFrom[i].Kind = KindCross
			case AliasCompose:
				n.DerivedFrom[i].Kind = KindGraft
			}
		}
	}
	if r.Marks != nil {
		n.Marks = append([]Mark{}, r.Marks...)
	}
	if r.Signature != nil {
		s := *r.Signature
		n.Signature = &s
	}
	return &n
}

// Validate checks a record against the spec's rules, after normalising a
// copy (so an unset licence or an alias kind is not a fault). A refusal is a
// *FieldError naming the field.
func (r *Record) Validate() error {
	n := r.Normalized()
	if n.Type != RecordType {
		return refuse("@type", "%q is not %q", n.Type, RecordType)
	}
	if n.ModelCID == "" {
		return refuse("modelCID", "missing: a record names the model it is about")
	}
	if !ValidCID(n.ModelCID) {
		return refuse("modelCID", "%q is not a CID", n.ModelCID)
	}
	if len(n.Model) > 0 && !isJSONObject(n.Model) {
		return refuse("model", "not a JSON object")
	}
	forks := 0
	for i, d := range n.DerivedFrom {
		if !ValidCID(d.CID) {
			return refuse("derivedFrom", "entry %d: %q is not a CID", i, d.CID)
		}
		if d.CID == n.ModelCID {
			return refuse("derivedFrom", "entry %d: a model cannot grow from itself", i)
		}
		switch d.Kind {
		case KindFork:
			forks++
		case KindCross, KindGraft, KindRefine:
		case "":
			return refuse("kind", "entry %d: missing", i)
		default:
			return refuse("kind", "entry %d: %q is not one of fork, cross, graft, refine (or merge, compose)", i, d.Kind)
		}
	}
	if forks > 1 {
		return refuse("derivedFrom", "%d fork parents: a model is a fork of one model", forks)
	}
	if c := utf8.RuneCountInString(n.MadeWith); c > MaxMadeWith {
		return refuse("madeWith", "%d characters, at most %d", c, MaxMadeWith)
	}
	switch n.License {
	case LicenseCC0, LicenseCCBY, LicenseAllRightsReserved:
	default:
		return refuse("license", "%q is not one of CC0-1.0, CC-BY-4.0, all-rights-reserved", n.License)
	}
	switch n.Visibility {
	case VisibilityPublic, VisibilityPrivate:
	default:
		return refuse("visibility", "%q is not public or private", n.Visibility)
	}
	if n.Verdict == "" && n.present["verdict"] {
		return refuse("verdict", "empty: to clear a verdict, leave it out")
	}
	switch n.Verdict {
	case "", VerdictKeep, VerdictDrop, VerdictStar:
	default:
		return refuse("verdict", "%q is not keep, drop or star", n.Verdict)
	}
	if n.Signature != nil && n.Signature.SignedFields != nil && len(n.Signature.SignedFields) == 0 {
		return refuse("signature", "signedFields is empty: a signature over no fields")
	}
	for i, m := range n.Marks {
		switch m.TargetKind {
		case TargetPlace, TargetTransition:
		default:
			return refuse("targetKind", "mark %d: %q is not place or transition", i, m.TargetKind)
		}
		if m.Target == "" {
			return refuse("target", "mark %d: missing the place or transition id", i)
		}
		if m.Note == "" {
			return refuse("note", "mark %d: empty", i)
		}
		if c := utf8.RuneCountInString(m.Note); c > MaxMarkNote {
			return refuse("note", "mark %d: %d characters, at most %d", i, c, MaxMarkNote)
		}
	}
	return nil
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

func isJSONObject(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && b[0] == '{' && json.Valid(b)
}

// ---- reading

// decodeObject reads a JSON object into its raw members, refusing anything
// else with field as the fault.
func decodeObject(data []byte, field string) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return nil, refuse(field, "not a JSON object")
	}
	return m, nil
}

func readString(m map[string]json.RawMessage, key, field string, dst *string) (bool, error) {
	raw, ok := m[key]
	if !ok {
		return false, nil
	}
	delete(m, key)
	if isNull(raw) || json.Unmarshal(raw, dst) != nil {
		return true, refuse(field, "not a string")
	}
	return true, nil
}

// UnmarshalJSON reads a record without defaults or validation; Parse is the
// reader to use.
func (r *Record) UnmarshalJSON(data []byte) error {
	m, err := decodeObject(data, "record")
	if err != nil {
		return err
	}
	*r = Record{present: map[string]bool{}}
	if raw, ok := m["@context"]; ok {
		delete(m, "@context")
		if isNull(raw) {
			return refuse("@context", "null")
		}
		r.Context = append(json.RawMessage(nil), bytes.TrimSpace(raw)...)
	}
	for _, f := range []struct {
		key string
		dst *string
	}{
		{"@type", &r.Type}, {"modelCID", &r.ModelCID},
		{"madeWith", &r.MadeWith}, {"license", &r.License}, {"visibility", &r.Visibility},
		{"author", &r.Author}, {"verdict", &r.Verdict}, {"judgedBy", &r.JudgedBy},
	} {
		ok, err := readString(m, f.key, f.key, f.dst)
		if err != nil {
			return err
		}
		switch f.key {
		case "@type", "license", "visibility", "verdict":
			r.present[f.key] = ok
		}
	}
	if raw, ok := m["model"]; ok {
		delete(m, "model")
		if !isJSONObject(raw) {
			return refuse("model", "not a JSON object")
		}
		r.Model = append(json.RawMessage(nil), raw...)
	}
	if raw, ok := m["derivedFrom"]; ok {
		delete(m, "derivedFrom")
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil || items == nil {
			return refuse("derivedFrom", "not a list")
		}
		if len(items) > 0 {
			r.DerivedFrom = make([]Derivation, len(items))
		}
		for i, it := range items {
			if err := r.DerivedFrom[i].UnmarshalJSON(it); err != nil {
				return err
			}
		}
	}
	if raw, ok := m["marks"]; ok {
		delete(m, "marks")
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil || items == nil {
			return refuse("marks", "not a list")
		}
		if len(items) > 0 {
			r.Marks = make([]Mark, len(items))
		}
		for i, it := range items {
			if err := r.Marks[i].UnmarshalJSON(it); err != nil {
				return err
			}
		}
	}
	if raw, ok := m["signature"]; ok {
		delete(m, "signature")
		r.Signature = &Signature{}
		if err := r.Signature.UnmarshalJSON(raw); err != nil {
			return err
		}
	}
	if len(m) > 0 {
		r.Extra = m
	}
	return nil
}

// UnmarshalJSON reads one derivedFrom entry.
func (d *Derivation) UnmarshalJSON(data []byte) error {
	m, err := decodeObject(data, "derivedFrom")
	if err != nil {
		return err
	}
	*d = Derivation{}
	if _, err := readString(m, "cid", "derivedFrom", &d.CID); err != nil {
		return err
	}
	if _, err := readString(m, "kind", "kind", &d.Kind); err != nil {
		return err
	}
	if _, err := readString(m, "note", "note", &d.Note); err != nil {
		return err
	}
	if len(m) > 0 {
		d.Extra = m
	}
	return nil
}

// UnmarshalJSON reads one mark.
func (mk *Mark) UnmarshalJSON(data []byte) error {
	m, err := decodeObject(data, "marks")
	if err != nil {
		return err
	}
	*mk = Mark{}
	if _, err := readString(m, "target", "target", &mk.Target); err != nil {
		return err
	}
	if _, err := readString(m, "targetKind", "targetKind", &mk.TargetKind); err != nil {
		return err
	}
	if _, err := readString(m, "note", "note", &mk.Note); err != nil {
		return err
	}
	if len(m) > 0 {
		mk.Extra = m
	}
	return nil
}

// UnmarshalJSON reads a signature.
func (s *Signature) UnmarshalJSON(data []byte) error {
	m, err := decodeObject(data, "signature")
	if err != nil {
		return err
	}
	*s = Signature{}
	for _, f := range []struct {
		key string
		dst *string
	}{{"@type", &s.Type}, {"sigType", &s.SigType}, {"publicKey", &s.PublicKey}, {"sig", &s.Sig}} {
		if _, err := readString(m, f.key, "signature", f.dst); err != nil {
			return err
		}
	}
	if raw, ok := m["signedFields"]; ok {
		delete(m, "signedFields")
		if err := json.Unmarshal(raw, &s.SignedFields); err != nil || s.SignedFields == nil {
			return refuse("signedFields", "not a list of field names")
		}
	}
	if len(m) > 0 {
		s.Extra = m
	}
	return nil
}

// ---- writing

// object writes a JSON object member by member, in the order given, without
// HTML escaping.
type object struct {
	buf   bytes.Buffer
	first bool
	err   error
}

func newObject() *object { o := &object{first: true}; o.buf.WriteByte('{'); return o }

func (o *object) put(key string, v any) {
	if o.err != nil {
		return
	}
	if !o.first {
		o.buf.WriteByte(',')
	}
	o.first = false
	k, _ := marshalNoHTML(key)
	o.buf.Write(k)
	o.buf.WriteByte(':')
	b, err := marshalNoHTML(v)
	if err != nil {
		o.err = err
		return
	}
	o.buf.Write(b)
}

func (o *object) extras(extra map[string]json.RawMessage) {
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		o.put(k, extra[k])
	}
}

func (o *object) bytes() ([]byte, error) {
	if o.err != nil {
		return nil, o.err
	}
	o.buf.WriteByte('}')
	return o.buf.Bytes(), nil
}

func marshalNoHTML(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// MarshalJSON writes the record as it stands (call Normalized first for the
// defaults). Known fields come in the spec's order, then unknown keys sorted.
// It does not HTML-escape; json.Marshal re-escapes <, > and & in any
// Marshaler's output, which is the same JSON value.
func (r Record) MarshalJSON() ([]byte, error) {
	o := newObject()
	// an empty free-text field is absent; @type, license, visibility and
	// verdict read as "" are written back as "" (and refused on re-read)
	str := func(key, v string) {
		if v != "" || r.present[key] {
			o.put(key, v)
		}
	}
	if len(r.Context) > 0 {
		o.put("@context", r.Context)
	}
	str("@type", r.Type)
	str("modelCID", r.ModelCID)
	if len(r.Model) > 0 {
		o.put("model", r.Model)
	}
	if len(r.DerivedFrom) > 0 {
		o.put("derivedFrom", r.DerivedFrom)
	}
	str("madeWith", r.MadeWith)
	str("license", r.License)
	str("visibility", r.Visibility)
	str("author", r.Author)
	str("verdict", r.Verdict)
	str("judgedBy", r.JudgedBy)
	if len(r.Marks) > 0 {
		o.put("marks", r.Marks)
	}
	if r.Signature != nil {
		o.put("signature", r.Signature)
	}
	o.extras(r.Extra)
	return o.bytes()
}

// MarshalJSON writes one derivedFrom entry.
func (d Derivation) MarshalJSON() ([]byte, error) {
	o := newObject()
	o.put("cid", d.CID)
	o.put("kind", d.Kind)
	if d.Note != "" {
		o.put("note", d.Note)
	}
	o.extras(d.Extra)
	return o.bytes()
}

// MarshalJSON writes one mark.
func (mk Mark) MarshalJSON() ([]byte, error) {
	o := newObject()
	o.put("target", mk.Target)
	o.put("targetKind", mk.TargetKind)
	o.put("note", mk.Note)
	o.extras(mk.Extra)
	return o.bytes()
}

// MarshalJSON writes a signature.
func (s Signature) MarshalJSON() ([]byte, error) {
	o := newObject()
	for _, f := range []struct{ key, v string }{
		{"@type", s.Type}, {"sigType", s.SigType}, {"publicKey", s.PublicKey}, {"sig", s.Sig},
	} {
		if f.v != "" {
			o.put(f.key, f.v)
		}
	}
	if s.SignedFields != nil {
		o.put("signedFields", s.SignedFields)
	}
	o.extras(s.Extra)
	return o.bytes()
}
