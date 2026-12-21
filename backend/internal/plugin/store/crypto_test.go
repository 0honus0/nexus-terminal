package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretScopes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backend.key")
	s := Service{KeyPath: path}
	sealed, err := s.Namespace("scope-a").Seal("test-value")
	if err != nil || strings.Contains(sealed, "test-value") {
		t.Fatal("invalid ciphertext", err)
	}
	again, err := s.Namespace("scope-a").Seal("test-value")
	if err != nil || again == sealed {
		t.Fatal("nonce reused")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 || info.Size() != 32 {
		t.Fatal("invalid master key file", err)
	}
	restarted := Service{KeyPath: path}
	got, err := restarted.Namespace("scope-a").Open(sealed)
	if err != nil || got != "test-value" {
		t.Fatal("cannot reopen saved data", err)
	}
	if _, err := restarted.Namespace("scope-b").Open(sealed); err == nil {
		t.Fatal("cross-plugin decryption")
	}
	if _, err := restarted.Namespace("scope-a").Open(sealed + "AA"); err == nil {
		t.Fatal("modified ciphertext accepted")
	}
}

func TestKeyPublicationNeverReplacesExistingData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backend.key")
	if err := os.WriteFile(path, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishKey(path, make([]byte, 32)); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	s := Service{KeyPath: path}
	if _, err := s.encryption(); err == nil {
		t.Fatal("short key accepted")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "short" {
		t.Fatal("key replaced", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("staged key left behind", err)
	}
}
