package lineage

import (
	"encoding/json"
	"errors"
	"strings"
)

// Refusals of StorableOnServer.
var (
	ErrPrivate            = errors.New("it is private: private models are never stored or shared")
	ErrNotCreativeCommons = errors.New("pflow.xyz stores only Creative Commons models (CC0 1.0 or CC BY 4.0)")
)

// Fork warnings, as ForkWarnings gives them.
const (
	WarnForkAllRightsReserved = "its author has not granted reuse, so this fork may not be shared or published without their permission"
	WarnForkCCBY              = "a fork of a CC BY 4.0 model must credit its author"
)

// DefaultBase is the site a model page's lineage links point at.
const DefaultBase = "https://pflow.xyz"

// LicenseURL is the licence's deed URL, or "" for all rights reserved and
// for anything that is not one of the three exact ids (including "").
func LicenseURL(id string) string {
	switch id {
	case LicenseCC0:
		return "https://creativecommons.org/publicdomain/zero/1.0/"
	case LicenseCCBY:
		return "https://creativecommons.org/licenses/by/4.0/"
	}
	return ""
}

// StorableOnServer says whether pflow.xyz may store the model: only public
// Creative Commons models (CC0 1.0 or CC BY 4.0). It returns ErrPrivate or
// ErrNotCreativeCommons otherwise.
func (r *Record) StorableOnServer() error {
	n := r.Normalized()
	if n.Visibility == VisibilityPrivate {
		return ErrPrivate
	}
	switch n.License {
	case LicenseCC0, LicenseCCBY:
		return nil
	}
	return ErrNotCreativeCommons
}

// Fork starts the record of a fork of the model parentCID. The licence and
// visibility are the parent record's (CC0 1.0 and public when parent is
// nil); its maker may change them afterwards. ModelCID is left empty, for the
// caller to fill once the new net is sealed.
func Fork(parentCID string, parent *Record, madeWith, author string) *Record {
	r := &Record{
		Context:     json.RawMessage(`"` + Context + `"`),
		Type:        RecordType,
		DerivedFrom: []Derivation{{CID: parentCID, Kind: KindFork}},
		MadeWith:    madeWith,
		Author:      author,
		License:     LicenseCC0,
		Visibility:  VisibilityPublic,
	}
	if parent != nil {
		p := parent.Normalized()
		r.License = p.License
		r.Visibility = p.Visibility
	}
	return r
}

// ForkWarnings are what a maker should be told before forking parent: that
// an all-rights-reserved model may not be shared or published without its
// author's permission, or that a CC BY 4.0 model must be credited. A fork
// is still allowed locally.
func ForkWarnings(parent *Record) []string {
	if parent == nil {
		return nil
	}
	switch parent.Normalized().License {
	case LicenseAllRightsReserved:
		return []string{WarnForkAllRightsReserved}
	case LicenseCCBY:
		return []string{WarnForkCCBY}
	}
	return nil
}

// ProvEmbed gives the JSON-LD fields a model page (a CreativeWork) gains from
// its record: "prov:wasDerivedFrom" (one {"@id": base/o/<cid>} per parent)
// when there are parents, and "license" (the deed URL) unless the model is
// all rights reserved. base defaults to DefaultBase.
func ProvEmbed(r *Record, base string) map[string]any {
	if base == "" {
		base = DefaultBase
	}
	base = strings.TrimRight(base, "/")
	out := map[string]any{}
	n := r.Normalized()
	if len(n.DerivedFrom) > 0 {
		parents := make([]any, len(n.DerivedFrom))
		for i, d := range n.DerivedFrom {
			parents[i] = map[string]any{"@id": base + "/o/" + d.CID}
		}
		out["prov:wasDerivedFrom"] = parents
	}
	if u := LicenseURL(n.License); u != "" {
		out["license"] = u
	}
	return out
}
