package backend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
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
			p = filepath.Join(s.Directory, "backend.key")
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

func (inst *Instance) crypt(method string, input []byte) ([]byte, error) {
	var req struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(input, &req) != nil {
		return nil, errInvalid
	}
	var err error
	if method == "crypto.seal" {
		req.Value, err = inst.service.Seal(inst.id, req.Value)
	} else {
		req.Value, err = inst.service.Open(inst.id, req.Value)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(req)
}

// Seal binds a secret to the plugin and the current installation.
func (s *Service) Seal(pluginID, value string) (string, error) {
	aead, err := s.encryption()
	if err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nil, nil, []byte(value), []byte(pluginID))), nil
}

// Open authenticates the plugin identity before returning a secret.
func (s *Service) Open(pluginID, value string) (string, error) {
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
