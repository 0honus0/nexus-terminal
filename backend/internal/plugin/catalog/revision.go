package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// All inputs are immutable, JSON-only values from the installation contract.
func Revision(item any) string {
	raw, err := json.Marshal(item)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
