package backup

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
	"unicode/utf8"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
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
	// Public AES-GCM additional authenticated data binds the format, owner
	// and purpose. Its exact bytes are part of the NXC1 backup file format.
	backupAAD = `["nexus.encryption.data.v1","` + PluginID + `","nexus.backup.v1"]`
)

type backupFile struct {
	Format  int    `json:"format"`
	Payload string `json:"payload"`
}

type archive struct {
	Packages   []backupPackage `json:"packages"`
	Entries    []entry         `json:"entries"`
	References []reference     `json:"references"`

	revision  string
	documents []restoreDocument
}

// Populated from local registrations during validation. Archive order
// never determines the order of owner locks.
type restoreDocument struct {
	source storeapi.Source
	value  string
}

type backupPackage struct {
	PluginID      string            `json:"pluginId"`
	PluginVersion string            `json:"pluginVersion"`
	DependsOn     map[string]string `json:"dependsOn"`
}

type entry struct {
	PluginID      string      `json:"pluginId"`
	PluginVersion string      `json:"pluginVersion,omitempty"`
	Table         declaration `json:"table"`
	Rows          []row       `json:"rows"`
}

type declaration struct {
	Table   string            `json:"table"`
	Version int               `json:"version"`
	Keys    []string          `json:"keys"`
	Fields  map[string]string `json:"fields"`
}

type row = storeapi.StorageRow

func document(source storeapi.Source) declaration {
	return declaration{
		Table: source.DocumentName(), Version: source.DocumentVersion(), Keys: []string{"id"},
		Fields: map[string]string{"id": "plain", "value": "plain"},
	}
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
	// The encrypted payload is never embedded in HTML. Avoid expanding
	// ordinary plugin strings such as "<" to six-byte Unicode escapes.
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(contents); err != nil {
		return backupFile{}, err
	}
	defer clear(data.Bytes())
	raw := data.Bytes()[:data.Len()-1] // omit the encoder's trailing newline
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
	sealed := aead.Seal(nil, header[nonceAt:], compressed.Bytes(), append(header, backupAAD...))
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

func (s *Service) decodeArchive(file backupFile, password string) (*archive, error) {
	envelope, err := base64.StdEncoding.Strict().DecodeString(file.Payload)
	if err != nil || len(envelope) < bodyAt || string(envelope[:len(prefix)]) != prefix {
		return nil, errDecrypt
	}
	aead, err := passwordCipher(password, envelope[len(prefix):nonceAt])
	if err != nil {
		return nil, errDecrypt
	}
	// Limit capacity before appending AAD so the authentication tag is not overwritten.
	aad := append(envelope[:tagAt:tagAt], backupAAD...)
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
	return s.parseArchive(data)
}

func (s *Service) parseArchive(data []byte) (*archive, error) {
	var contents archive
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(data) || decoder.Decode(&contents) != nil || decoder.Decode(new(any)) != io.EOF || contents.Packages == nil {
		return nil, errInvalid
	}
	if err := s.validate(&contents); err != nil {
		return nil, err
	}
	return &contents, nil
}

func (s *Service) validate(a *archive) error {
	n := len(a.Entries) - len(a.Packages)
	if n < 0 || n > len(s.sources) || a.References == nil || a.Entries == nil {
		return errMismatch
	}
	type identity struct{ owner, name string }
	records := make(map[identity]entry, n)
	for _, record := range a.Entries[:n] {
		key := identity{record.PluginID, record.Table.Table}
		if _, exists := records[key]; exists || record.PluginVersion != "" {
			return errMismatch
		}
		records[key] = record
	}
	documents := make([]restoreDocument, 0, n)
	for _, source := range s.sources {
		key := identity{source.Owner, source.DocumentName()}
		record, ok := records[key]
		// A document added on the target keeps its current data.
		if !ok {
			continue
		}
		if !reflect.DeepEqual(record.Table, document(source)) {
			return errMismatch
		}
		if len(record.Rows) != 1 || record.Rows[0].ID != "owner" || record.Rows[0].Secret || source.Validate(record.Rows[0].Value) != nil {
			return errInvalid
		}
		documents = append(documents, restoreDocument{source, record.Rows[0].Value})
	}
	if len(documents) != n {
		return errMismatch
	}
	if err := s.validatePlugins(a, a.Entries[n:]); err != nil {
		return err
	}
	a.documents = documents
	return nil
}
