# Lineage Package

The pflow model record: where a Petri-net model came from, what others may do
with it, how a curator judged it, and what a reader noticed in it.

The full specification is
[pflow-xyz `docs/lineage.md`](https://github.com/pflow-xyz/pflow-xyz/blob/main/docs/lineage.md).
This package follows it, and pflow-xyz (JS) and pflow-rs (Rust) follow the same
text.

All three are held to the same conformance vectors,
[`testdata/record-vectors.json`](testdata/record-vectors.json).

## Why a record beside the net

A net's CID is the hash of its sealed JSON-LD. Anything inside the net document
moves that CID.

Lineage, licence, verdicts and marks must not move it.

A signature over the CID cannot sit inside what the CID hashes.

A verdict or a mark changes over time, and judging a model must not make a new
model.

So the record is its own small JSON-LD object. It names the model by CID
(`modelCID`), and may carry the net itself (`model`) when the two travel as one
file.

The net document, its CID and the sealing contract are unchanged.

## Quick start

```go
r, err := lineage.Parse(data) // aliases rewritten, defaults applied, validated
var fe *lineage.FieldError
if errors.As(err, &fe) {
    // fe.Field names the field at fault: "license", "kind", "derivedFrom", ...
}

payload, _ := lineage.SigningPayload(r) // the exact bytes a signature covers

child := lineage.Fork(parentCID, r, "hand", "github:example")
warnings := lineage.ForkWarnings(r)     // credit a CC BY parent; ask an all-rights-reserved one
child.ModelCID = newCID                 // once the new net is sealed

if err := child.StorableOnServer(); err != nil {
    // private, or not Creative Commons
}
```

## Fields

| field | values | default |
|---|---|---|
| `@context` | `https://pflow.xyz/schema`, or the record's own (kept as it is) | added when absent |
| `@type` | `ModelRecord` (anything else is refused) | added |
| `modelCID` | a CID, required | |
| `model` | the net itself (a JSON object) | none |
| `derivedFrom` | list of `{cid, kind, note?}` | none |
| `derivedFrom[].kind` | `fork` · `cross` · `graft` · `refine` (read aliases `merge` → `cross`, `compose` → `graft`) | |
| `madeWith` | free text, at most 200 characters: `hand`, `mcp`, or a tool's name | none |
| `license` | `CC0-1.0` · `CC-BY-4.0` · `all-rights-reserved` | `CC0-1.0` |
| `visibility` | `public` · `private` | `public` |
| `author` | a signer identity: `did:key:…`, `0x…`, `github:<id>` | none |
| `verdict` | `keep` · `drop` · `star` | none (not judged) |
| `judgedBy` | who gave the verdict | none |
| `marks` | list of `{target, targetKind, note}`, `targetKind` `place` · `transition` | none |
| `signature` | `{@type, sigType, publicKey, sig, signedFields}` | none |

Unknown keys are kept on read and written back, at every level: the record,
each `derivedFrom` entry, each mark, the signature.

An unknown key is signed only when `signedFields` names it.

An empty `madeWith`, `author`, `judgedBy` or edge `note` reads as absent, and so
does an empty `derivedFrom` or `marks` list. None of them is written back.

An empty `license`, `visibility` or `verdict` is refused. To clear a verdict,
leave it out.

A known field that is `null` is refused, naming the field.

An empty `signedFields` list is refused: a signature over no fields says nothing.

Length limits count Unicode code points.

A model is a fork of one model: at most one `derivedFrom` entry has kind `fork`.

A model cannot be derived from itself.

## Licences

Code is MIT. Models and all content (example nets, ontology, docs content) are
CC0 1.0.

A new model defaults to CC0 1.0.

Its maker may choose CC BY 4.0 or All rights reserved instead.

The ids are exact. A record that says `cc0`, `CC0` or `cc-by` is refused, and so
is any other word.

Private is a visibility, not a licence. A private model never leaves the machine
it was made on.

pflow.xyz stores only public Creative Commons models: CC0 1.0 or CC BY 4.0.
`StorableOnServer` gives the reason for a refusal.

A fork inherits its parent's licence and visibility. Its maker may change them
afterwards.

A fork of a CC BY 4.0 model must credit its author.

A fork of an all-rights-reserved model is allowed locally, is warned about, and
cannot be stored on the server.

## Signatures

The signing payload is the RFC 8785 (JCS) canonical JSON of the record's fields
named in `signature.signedFields`, or in `DefaultSignedFields` when that is
absent: `modelCID`, `derivedFrom`, `madeWith`, `license`, `visibility`,
`author`.

`verdict`, `judgedBy` and `marks` are not in the default list, so a judgement
can change without breaking a signature.

This package computes the payload. Verifying `eip191` or `ed25519` over it is
the application's job.

A signature is a claim, not proof of authorship. A key vouches for the signed
fields, which include the model's CID. It never proves who wrote the model.

## JSON-LD embed

`ProvEmbed` gives the fields a model page's JSON-LD gains from its record:
`prov:wasDerivedFrom` (one `{"@id": "https://pflow.xyz/o/<cid>"}` per parent),
and `license` as the licence's URL.

An all-rights-reserved model gets no `license`.

## Checking the model

When the record carries the net, `CheckModelCID` seals it with
`composite.Sealer` and refuses a `modelCID` that is not its CID.
