package preferences

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"

	"github.com/google/uuid"
)

const (
	credentialsID = "@nexus-terminal/credentials"
	connectionsID = "@nexus-terminal/connections"
	workspaceID   = "@nexus-terminal/workspace"
	filesID       = "@nexus-terminal/file-manager"
	desktopID     = "@nexus-terminal/remote-desktop"
)

// Only these plugin namespaces have a portable storage contract. Auth methods,
// the owner's account, sessions and unknown third-party data never enter it.
var portable = map[string]bool{
	credentialsID: true, connectionsID: true, workspaceID: true, filesID: true, desktopID: true,
}

var storageTable = declaration{
	Table: "storage", Version: 1, Keys: []string{"id"},
	Fields: map[string]string{"id": "plain", "value": "plain"},
}

var (
	pinKey   = regexp.MustCompile(`^rdp\.[0-9a-f]{64}$`)
	pinValue = regexp.MustCompile(`^"([0-9A-F]{2}:){31}[0-9A-F]{2}"$`)
	chunkKey = regexp.MustCompile(`^(vault|catalog|appearance|background)\.(true|false)\.[0-9]+$`)
)

func (a *archive) validateStorage(e *entry, types map[string]string) error {
	if e.Rows == nil {
		return errInvalid
	}
	if e.PluginID == credentialsID || e.PluginID == connectionsID {
		if e.PluginID == connectionsID {
			a.references = &references{Targets: []string{}, Proxies: []string{}, Desktops: []string{}}
		}
		if len(e.Rows) == 0 {
			return nil
		}
		raw, err := readDocument(e)
		if err != nil {
			return err
		}
		if e.PluginID == credentialsID {
			if !validVault(raw, types) {
				return errInvalid
			}
		} else if !a.references.collect(raw) {
			return errInvalid
		}
		return nil
	}
	values := map[string]string{}
	for _, r := range e.Rows {
		if values[r.ID] != "" || !r.Valid() {
			return errInvalid
		}
		values[r.ID] = r.Value
		switch e.PluginID {
		case desktopID:
			if !pinKey.MatchString(r.ID) || !pinValue.MatchString(r.Value) {
				return errInvalid
			}
		case filesID:
			if !validFileData(r) {
				return errInvalid
			}
		case workspaceID:
			switch r.ID {
			case "layouts.compact", "layouts.wide":
				var layout struct {
					Version int
					Locked  *bool
					Dock    map[string]json.RawMessage
				}
				if json.Unmarshal([]byte(r.Value), &layout) != nil || layout.Version != 4 || layout.Locked == nil || layout.Dock == nil {
					return errInvalid
				}
			case "catalog", "appearance":
			default:
				if !chunkKey.MatchString(r.ID) {
					return errMismatch
				}
			}
		}
	}
	if e.PluginID == workspaceID && !validAssets(values) {
		return errInvalid
	}
	return nil
}

func validFileData(r row) bool {
	switch r.ID {
	case "preferences":
		var prefs struct{ ConfirmDeletion *bool }
		return json.Unmarshal([]byte(r.Value), &prefs) == nil && prefs.ConfirmDeletion != nil
	case "favorites":
		var items []struct {
			ID, Name, Path string
			Version        uint64
		}
		if json.Unmarshal([]byte(r.Value), &items) != nil || items == nil {
			return false
		}
		for _, item := range items {
			if uuid.Validate(item.ID) != nil || item.Name == "" || item.Path == "" || item.Version == 0 {
				return false
			}
		}
		return true
	case "path-history":
		var paths []string
		return json.Unmarshal([]byte(r.Value), &paths) == nil && paths != nil
	}
	return false
}

// Each document publishes an index only after writing every chunk in its new
// slot. Export only that complete generation, even during a concurrent save.
type blob struct {
	Slot *bool `json:"slot"`
	Size int   `json:"size"`
}

type chunkInfo struct {
	document            string
	offset, size, total int
}

const documentChunk = 512 << 10

func activeChunks(values map[string]string) (map[string]chunkInfo, error) {
	expected := map[string]chunkInfo{}
	for _, name := range []string{"vault", "catalog", "appearance"} {
		raw, ok := values[name]
		if !ok {
			continue
		}
		var index struct{ Document, Image blob }
		if json.Unmarshal([]byte(raw), &index) != nil || index.Document.Size <= 0 || index.Image.Size < 0 || index.Image.Size > 5<<20 || name != "appearance" && index.Image.Size != 0 {
			return nil, errInvalid
		}
		for kind, b := range map[string]blob{name: index.Document, "background": index.Image} {
			if b.Size > 0 && b.Slot == nil {
				return nil, errInvalid
			}
			if b.Size > captureLimit || name != "vault" && b.Size > archiveLimit {
				return nil, errTooLarge
			}
			for i := 0; i < b.Size; i += documentChunk {
				expected[fmt.Sprintf("%s.%t.%d", kind, *b.Slot, i/documentChunk)] = chunkInfo{kind, i, min(documentChunk, b.Size-i), b.Size}
			}
		}
	}
	return expected, nil
}

func readDocument(e *entry) ([]byte, error) {
	name := "catalog"
	if e.PluginID == credentialsID {
		name = "vault"
	}
	values := map[string]string{}
	for _, r := range e.Rows {
		if !r.Valid() || values[r.ID] != "" || (r.ID != name && !chunkKey.MatchString(r.ID)) {
			return nil, errInvalid
		}
		values[r.ID] = r.Value
	}
	docs, err := decodeDocuments(values)
	if err != nil {
		return nil, err
	}
	if docs[name] == nil {
		return nil, errInvalid
	}
	return docs[name], nil
}

func decodeDocuments(values map[string]string) (map[string][]byte, error) {
	expected, err := activeChunks(values)
	if err != nil {
		return nil, err
	}
	docs := map[string][]byte{}
	for key, value := range values {
		if !chunkKey.MatchString(key) {
			continue
		}
		part, ok := expected[key]
		var encoded string
		if !ok || json.Unmarshal([]byte(value), &encoded) != nil || len(encoded) != base64.StdEncoding.EncodedLen(part.size) {
			return nil, errInvalid
		}
		data, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(data) != part.size {
			return nil, errInvalid
		}
		if part.document != "background" {
			if docs[part.document] == nil {
				docs[part.document] = make([]byte, part.total)
			}
			copy(docs[part.document][part.offset:], data)
		}
		delete(expected, key)
	}
	if len(expected) != 0 {
		return nil, errInvalid
	}
	return docs, nil
}

func validAssets(values map[string]string) bool {
	docs, err := decodeDocuments(values)
	if err != nil {
		return false
	}
	for name, raw := range docs {
		var doc struct {
			Commands, Themes, Presets, Preferences, Settings json.RawMessage
		}
		if json.Unmarshal(raw, &doc) != nil {
			return false
		}
		if name == "catalog" && (!jsonKind(doc.Commands, '[') || !jsonKind(doc.Themes, '[') || !jsonKind(doc.Preferences, '{')) {
			return false
		}
		if name == "appearance" && (!jsonKind(doc.Presets, '[') || !jsonKind(doc.Settings, '{')) {
			return false
		}
	}
	return true
}

func jsonKind(value json.RawMessage, kind byte) bool { return len(value) > 0 && value[0] == kind }

// Rust requires these fields even when their values are zero or false.
// Keep missing and null distinct from those values during a round trip.
type vault struct {
	Revision *int64 `json:"revision"`
	Items    []struct {
		Metadata struct {
			ID            string `json:"id"`
			Type          string `json:"type"`
			Name          string `json:"name"`
			Username      string `json:"username"`
			HasPassphrase *bool  `json:"hasPassphrase"`
			CreatedAt     *int64 `json:"createdAt"`
			UpdatedAt     *int64 `json:"updatedAt"`
		} `json:"metadata"`
		Sealed string `json:"sealed"`
	} `json:"items"`
}

// Local ciphertext is opened only on export, from trusted storage. Imported
// values are authenticated by the archive, validated and sealed under this host.
func (s *Service) transferVault(e *entry, export bool) error {
	if len(e.Rows) == 0 {
		return nil
	}
	data, err := readDocument(e)
	if err != nil {
		return err
	}
	defer clear(data)
	var v vault
	if s.Backends == nil || json.Unmarshal(data, &v) != nil || v.Items == nil {
		return errInvalid
	}
	for j, item := range v.Items {
		if export {
			v.Items[j].Sealed, err = s.Backends.Open(credentialsID, item.Sealed)
		} else {
			v.Items[j].Sealed, err = s.Backends.Seal(credentialsID, item.Sealed)
		}
		if err != nil {
			return errInvalid
		}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return errInvalid
	}
	defer clear(raw)
	// Re-sealing changes the size and often the number of chunks. Replacement
	// is transactional, so the target always starts with just the first slot.
	e.Rows = documentRows("vault", raw)
	return nil
}

func documentRows(name string, data []byte) []row {
	rows := []row{{ID: name, Value: fmt.Sprintf(`{"document":{"slot":true,"size":%d}}`, len(data))}}
	for offset := 0; offset < len(data); offset += documentChunk {
		part := data[offset:min(offset+documentChunk, len(data))]
		rows = append(rows, row{ID: fmt.Sprintf("%s.true.%d", name, offset/documentChunk), Value: `"` + base64.StdEncoding.EncodeToString(part) + `"`})
	}
	return rows
}

func validVault(value []byte, types map[string]string) bool {
	var v vault
	if json.Unmarshal(value, &v) != nil || v.Items == nil || v.Revision == nil || *v.Revision < 0 {
		return false
	}
	for _, item := range v.Items {
		meta := item.Metadata
		if meta.CreatedAt == nil || meta.UpdatedAt == nil || meta.HasPassphrase == nil {
			return false
		}
		var secret struct{ ID, Type, Password, PrivateKey, Passphrase string }
		if json.Unmarshal([]byte(item.Sealed), &secret) != nil ||
			len(meta.ID) != 36 || uuid.Validate(meta.ID) != nil || types[meta.ID] != "" || secret.ID != meta.ID || meta.Type != secret.Type ||
			meta.Name == "" || meta.Username == "" || stringLength(meta.Name) > 120 || stringLength(meta.Username) > 120 || *meta.HasPassphrase != (secret.Passphrase != "") {
			return false
		}
		switch meta.Type {
		case "password":
			if secret.Password == "" || stringLength(secret.Password) > 16384 || secret.PrivateKey != "" || secret.Passphrase != "" {
				return false
			}
		case "privateKey":
			if secret.PrivateKey == "" || len(secret.PrivateKey) > 65536 || stringLength(secret.Passphrase) > 1024 || secret.Password != "" {
				return false
			}
		default:
			return false
		}
		types[meta.ID] = meta.Type
	}
	return true
}

type references struct {
	Targets, Proxies, Desktops []string
}

// Rebuild from the committed catalog. A source reservation may still contain
// extra IDs while the connections plugin finishes a two-phase write.
func (r *references) collect(value []byte) bool {
	var db struct {
		Revision    *int64
		Connections []struct {
			ID, Type, Name, Host string
			CreatedAt            *int64 `json:"createdAt"`
			UpdatedAt            *int64 `json:"updatedAt"`
			Port                 int
			CredentialID         *string
			Route                *struct {
				Kind          string
				CredentialID  *string
				ConnectionIDs []string
			}
		}
		Tags                 []json.RawMessage
		TargetPins, JumpPins map[string]string
	}
	if json.Unmarshal(value, &db) != nil || db.Revision == nil || *db.Revision < 0 || db.Connections == nil || db.Tags == nil || db.TargetPins == nil || db.JumpPins == nil {
		return false
	}
	direct := map[string]bool{}
	for _, c := range db.Connections {
		if c.CreatedAt == nil || c.UpdatedAt == nil {
			return false
		}
		if _, exists := direct[c.ID]; exists || uuid.Validate(c.ID) != nil || c.Name == "" || c.Host == "" || c.Port < 1 || c.Port > 65535 || !slices.Contains([]string{"ssh", "rdp", "vnc"}, c.Type) {
			return false
		}
		direct[c.ID] = c.Type == "ssh" && c.Route == nil
		if c.CredentialID != nil {
			if c.Type == "ssh" {
				r.Targets = append(r.Targets, *c.CredentialID)
			} else {
				r.Desktops = append(r.Desktops, *c.CredentialID)
			}
		}
		if c.Route != nil && c.Route.CredentialID != nil {
			r.Proxies = append(r.Proxies, *c.Route.CredentialID)
		}
	}
	for _, c := range db.Connections {
		if c.Route == nil {
			continue
		}
		for _, id := range c.Route.ConnectionIDs {
			if !direct[id] {
				return false
			}
		}
	}
	for _, ids := range []*[]string{&r.Targets, &r.Proxies, &r.Desktops} {
		slices.Sort(*ids)
		*ids = slices.Compact(*ids)
	}
	return true
}

func (r *references) valid(types map[string]string) bool {
	for _, id := range r.Targets {
		if types[id] == "" {
			return false
		}
	}
	for _, ids := range [][]string{r.Proxies, r.Desktops} {
		for _, id := range ids {
			if types[id] != "password" {
				return false
			}
		}
	}
	return true
}
