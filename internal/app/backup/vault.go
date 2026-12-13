package backup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/0honus0/nexus-terminal/internal/platform/policy"
)

// Only the encrypted document needs translation. Its index points to the
// committed generation. Never export a retired slot with source ciphertext.
const documentChunk = 512 << 10

var vaultChunk = regexp.MustCompile(`^vault\.(true|false)\.[0-9]+$`)

type vaultIndex struct {
	fields map[string]json.RawMessage
	keys   []string
	size   int
}

func parseVaultIndex(raw string) (vaultIndex, error) {
	var index vaultIndex
	var doc map[string]json.RawMessage
	var slot *bool
	if json.Unmarshal([]byte(raw), &index.fields) != nil || json.Unmarshal(index.fields["document"], &doc) != nil ||
		len(doc) != 2 || json.Unmarshal(doc["slot"], &slot) != nil || slot == nil ||
		json.Unmarshal(doc["size"], &index.size) != nil || index.size <= 0 || index.size > captureLimit {
		return vaultIndex{}, errInvalid
	}
	index.keys = make([]string, (index.size+documentChunk-1)/documentChunk)
	for i := range index.keys {
		index.keys[i] = fmt.Sprintf("vault.%t.%d", *slot, i)
	}
	return index, nil
}

// Only capture may discard inactive blocks. Every block in the archive must
// belong to the indexed document, including when the namespace has other keys.
func readDocument(e *entry) ([]byte, map[string]json.RawMessage, error) {
	values := make(map[string]string)
	for _, r := range e.Rows {
		if r.ID != "vault" && !vaultChunk.MatchString(r.ID) {
			continue
		}
		if values[r.ID] != "" || !r.Valid() {
			return nil, nil, errInvalid
		}
		values[r.ID] = r.Value
	}
	if len(values) == 0 {
		return nil, nil, nil
	}
	index, err := parseVaultIndex(values["vault"])
	if err != nil || len(values) != 1+len(index.keys) {
		return nil, nil, errInvalid
	}
	data := make([]byte, 0, index.size)
	for _, key := range index.keys {
		size := min(documentChunk, index.size-len(data))
		var encoded string
		if json.Unmarshal([]byte(values[key]), &encoded) != nil || len(encoded) != base64.StdEncoding.EncodedLen(size) {
			return nil, nil, errInvalid
		}
		part, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(part) != size {
			return nil, nil, errInvalid
		}
		data = append(data, part...)
	}
	return data, index.fields, nil
}

type vaultDocument struct {
	index  map[string]json.RawMessage
	fields map[string]json.RawMessage
	items  []map[string]json.RawMessage
	values []string
}

// Preview checks the same envelope that restore will re-seal without using a
// host key. A portable secret is a JSON object string, never local ciphertext.
func readVault(e *entry, local bool) (*vaultDocument, error) {
	data, index, err := readDocument(e)
	if err != nil || data == nil {
		return nil, err
	}
	defer clear(data)
	doc := vaultDocument{index: index}
	if json.Unmarshal(data, &doc.fields) != nil || json.Unmarshal(doc.fields["items"], &doc.items) != nil || doc.items == nil {
		return nil, errInvalid
	}
	doc.values = make([]string, len(doc.items))
	for i, item := range doc.items {
		var value string
		if json.Unmarshal(item["sealed"], &value) != nil || value == "" {
			return nil, errInvalid
		}
		if !local && (!strings.HasPrefix(strings.TrimSpace(value), "{") || !json.Valid([]byte(value))) {
			return nil, errInvalid
		}
		doc.values[i] = value
	}
	return &doc, nil
}

// Leave plugin metadata, revisions and independent keys opaque. Only the
// sealed value changes when the destination uses another installation key.
func (s *Service) transferVault(e *entry, export bool) error {
	if e.PluginID != policy.VaultStorage {
		return nil
	}
	doc, err := readVault(e, export)
	if err != nil || doc == nil {
		return err
	}
	if s.Backends == nil {
		return errInvalid
	}
	transform := s.Backends.Seal
	if export {
		transform = s.Backends.Open
	}
	for i, item := range doc.items {
		converted, err := transform(e.PluginID, doc.values[i])
		if err != nil {
			return errInvalid
		}
		item["sealed"], err = json.Marshal(converted)
		if err != nil {
			return errInvalid
		}
	}
	doc.fields["items"], err = json.Marshal(doc.items)
	if err != nil {
		return errInvalid
	}
	raw, err := json.Marshal(doc.fields)
	if err != nil {
		return errInvalid
	}
	defer clear(raw)
	// Replace only the active document pointer. Other index fields belong to
	// the plugin and may include integers that cannot round-trip as float64.
	doc.index["document"] = fmt.Appendf(nil, `{"slot":true,"size":%d}`, len(raw))
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(doc.index); err != nil {
		return errInvalid
	}
	rows := documentRows("vault", raw, strings.TrimSuffix(out.String(), "\n"))
	for _, r := range e.Rows {
		if r.ID != "vault" && !vaultChunk.MatchString(r.ID) {
			rows = append(rows, r)
		}
	}
	e.Rows = rows
	return nil
}

func documentRows(name string, data []byte, index string) []row {
	rows := []row{{ID: name, Value: index}}
	for offset := 0; offset < len(data); offset += documentChunk {
		part := data[offset:min(offset+documentChunk, len(data))]
		rows = append(rows, row{ID: fmt.Sprintf("%s.true.%d", name, offset/documentChunk), Value: `"` + base64.StdEncoding.EncodeToString(part) + `"`})
	}
	return rows
}
