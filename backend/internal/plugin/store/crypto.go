package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
)

// Keep the master key separate from SQLite and the disposable shadow directory.
func (s *Service) encryption() (cipher.AEAD, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if s.key == nil {
		p := s.KeyPath
		if p == "" {
			return nil, errInvalid
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			data = make([]byte, 32)
			rand.Read(data)
			if err = publishKey(p, data); errors.Is(err, os.ErrExist) {
				data, err = os.ReadFile(p)
			}
		}
		if err != nil || len(data) != 32 {
			return nil, errInvalid
		}
		s.key = data
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Seal binds a secret to the plugin and the current installation.
func (n Namespace) Seal(value string) (string, error) { return n.service.seal(n.id, value) }

func (s *Service) seal(pluginID, value string) (string, error) {
	aead, err := s.encryption()
	if err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nil, nil, []byte(value), []byte(pluginID))), nil
}

// Open authenticates the plugin identity before returning a secret.
func (n Namespace) Open(value string) (string, error) { return n.service.open(n.id, value) }

func (s *Service) open(pluginID, value string) (string, error) {
	raw, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil {
		return "", errInvalid
	}
	aead, err := s.encryption()
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, nil, raw, []byte(pluginID))
	if err != nil {
		return "", errInvalid
	}
	return string(plain), nil
}

// Only a complete, synced key may become visible. A competing creator wins
// without ever replacing a key already in use by another service.
func publishKey(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".backend-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
