package preferences

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"reflect"

	"github.com/0honus0/nexus-terminal/internal/backend"
	"github.com/0honus0/nexus-terminal/internal/version"
	"golang.org/x/crypto/scrypt"
)

const (
	archiveLimit = 16 << 20
	payloadLimit = 4 * ((archiveLimit + 64*1024 + 2) / 3)
	requestLimit = payloadLimit + 1024 + 6*1024 + 128

	// NXC1 password mode: magic, mode, salt, nonce, tag, ciphertext.
	prefix  = "NXC1\x01"
	nonceAt = len(prefix) + 16
	tagAt   = nonceAt + 12
	bodyAt  = tagAt + 16
	domain  = `["nexus.encryption.data.v1","@nexus-terminal/backup","nexus.backup.v1"]`
)

type backupFile struct {
	Format  int    `json:"format"`
	Payload string `json:"payload"`
}

type archive struct {
	Packages []backupPackage `json:"packages"`
	Entries  []entry         `json:"entries"`

	settings   map[string]any
	references *references
	revision   string
}

type backupPackage struct {
	PluginID      string            `json:"pluginId"`
	PluginVersion string            `json:"pluginVersion"`
	DependsOn     map[string]string `json:"dependsOn"`
	Enabled       bool              `json:"enabled"`
}

type entry struct {
	PluginID      string      `json:"pluginId"`
	PluginVersion string      `json:"pluginVersion"`
	Table         declaration `json:"table"`
	Rows          []row       `json:"rows"`
}

type declaration struct {
	Table   string            `json:"table"`
	Version int               `json:"version"`
	Keys    []string          `json:"keys"`
	Fields  map[string]string `json:"fields"`
}

type row = backend.StorageRow

var settingsTable = declaration{
	Table: "preferences", Version: 1, Keys: []string{"id"},
	Fields: map[string]string{"id": "plain", "value": "plain"},
}

func passwordCipher(password string, salt []byte) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encodeArchive(contents *archive, password string) (backupFile, error) {
	raw, err := json.Marshal(contents)
	if err != nil {
		return backupFile{}, err
	}
	defer clear(raw)
	if len(raw) > archiveLimit {
		return backupFile{}, errTooLarge
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(raw); err != nil {
		return backupFile{}, err
	}
	if err := writer.Close(); err != nil {
		return backupFile{}, err
	}
	defer clear(compressed.Bytes())
	header := make([]byte, tagAt)
	copy(header, prefix)
	rand.Read(header[len(prefix):])
	aead, err := passwordCipher(password, header[len(prefix):nonceAt])
	if err != nil {
		return backupFile{}, err
	}
	sealed := aead.Seal(nil, header[nonceAt:], compressed.Bytes(), append(header, domain...))
	tag := len(sealed) - aead.Overhead()
	envelope := append(header, sealed[tag:]...)
	envelope = append(envelope, sealed[:tag]...)
	if base64.StdEncoding.EncodedLen(len(envelope)) > payloadLimit {
		return backupFile{}, errTooLarge
	}
	return backupFile{Format: 1, Payload: base64.StdEncoding.EncodeToString(envelope)}, nil
}

var (
	errTooLarge     = errors.New("BACKUP_TOO_LARGE")
	errVersion      = errors.New("BACKUP_PLUGIN_VERSION_CONFLICT")
	errDependency   = errors.New("BACKUP_PLUGIN_DEPENDENCY_UNAVAILABLE")
	errRelationship = errors.New("BACKUP_RESTORE_RELATIONSHIP_UNSAFE")
	errTrigger      = errors.New("BACKUP_RESTORE_TRIGGER_UNSAFE")
	errDecrypt      = errors.New("BACKUP_DECRYPT_FAILED")
	errInvalid      = errors.New("BACKUP_FILE_INVALID")
	errMismatch     = errors.New("BACKUP_TARGET_MISMATCH")
)

func decodeArchive(file backupFile, password string) (*archive, error) {
	envelope, err := base64.StdEncoding.Strict().DecodeString(file.Payload)
	if err != nil || len(envelope) < bodyAt || string(envelope[:len(prefix)]) != prefix {
		return nil, errDecrypt
	}
	aead, err := passwordCipher(password, envelope[len(prefix):nonceAt])
	if err != nil {
		return nil, errDecrypt
	}
	// Limit capacity before appending AAD so the authentication tag is not overwritten.
	aad := append(envelope[:tagAt:tagAt], domain...)
	sealed := append(envelope[bodyAt:], envelope[tagAt:bodyAt]...)
	plain, err := aead.Open(nil, envelope[nonceAt:tagAt], sealed, aad)
	if err != nil {
		return nil, errDecrypt
	}
	defer clear(plain)
	reader, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, errInvalid
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, archiveLimit+1))
	defer clear(data)
	if len(data) > archiveLimit {
		return nil, errTooLarge
	}
	if err != nil {
		return nil, errInvalid
	}
	return parseArchive(data)
}

func parseArchive(data []byte) (*archive, error) {
	var contents archive
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&contents) != nil || decoder.Decode(new(any)) != io.EOF || contents.Packages == nil {
		return nil, errInvalid
	}
	if err := contents.validate(); err != nil {
		return nil, err
	}
	return &contents, nil
}

func (a *archive) validate() error {
	if len(a.Entries) != 1+len(a.Packages) || len(a.Packages) > len(portable) {
		return errMismatch
	}
	record := a.Entries[0]
	if record.PluginID != settingsID || record.PluginVersion != version.Host || !reflect.DeepEqual(record.Table, settingsTable) {
		return errMismatch
	}
	if len(record.Rows) != 1 || record.Rows[0].ID != "owner" || json.Unmarshal([]byte(record.Rows[0].Value), &a.settings) != nil || !validSettings(a.settings, false) {
		return errInvalid
	}
	seen := map[string]bool{}
	types := map[string]string{}
	for i, p := range a.Packages {
		e := &a.Entries[i+1]
		if !portable[p.PluginID] || seen[p.PluginID] || p.PluginID != e.PluginID || p.PluginVersion == "" || p.PluginVersion != e.PluginVersion || !reflect.DeepEqual(e.Table, storageTable) {
			return errMismatch
		}
		seen[p.PluginID] = true
		if err := a.validateStorage(e, types); err != nil {
			return err
		}
	}
	if seen[connectionsID] && (!seen[credentialsID] || !a.references.valid(types)) {
		return errRelationship
	}
	return nil
}
