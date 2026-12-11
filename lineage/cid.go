package lineage

import (
	"encoding/json"

	"github.com/pflow-xyz/go-pflow/composite"
)

// CheckModelCID seals r.Model with composite.Sealer (by default
// composite.SealNet) and refuses, on field modelCID, a record whose modelCID
// is not that CID. A record without a model passes: there is nothing here to
// check.
func CheckModelCID(r *Record) error {
	if len(r.Model) == 0 {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal(r.Model, &doc); err != nil || doc == nil {
		return refuse("model", "not a JSON object")
	}
	cid, err := composite.Sealer(doc)
	if err != nil {
		return refuse("model", "cannot be sealed here: %v", err)
	}
	if cid != r.ModelCID {
		return refuse("modelCID", "%q is not the model's CID, which is %q", r.ModelCID, cid)
	}
	return nil
}
