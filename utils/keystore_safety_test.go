package utils

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestMasterKeyNeverReplacedAndExclusiveFreshCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	if _, err := loadPersistentKey(path, "", false); err == nil {
		t.Fatal("missing existing key accepted")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("existing-db path generated a key")
	}
	bad := []byte("synthetic-invalid-key")
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	for _, allowNew := range []bool{false, true} {
		if _, err := loadPersistentKey(path, "", allowNew); err == nil {
			t.Fatal("invalid key accepted")
		}
		actual, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(actual, bad) {
			t.Fatal("invalid key overwritten")
		}
	}
	other := filepath.Join(t.TempDir(), "master.key")
	first, err := loadPersistentKey(other, "", true)
	if err != nil || len(first) != 32 {
		t.Fatalf("new install did not create key: %v", err)
	}
	raw, err := os.ReadFile(other)
	if err != nil || len(raw) != 64 {
		t.Fatal("fresh persistent key invalid")
	}
	second, err := loadPersistentKey(other, "", false)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("valid existing key changed")
	}
	after, err := os.ReadFile(other)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("original key bytes changed")
	}
	if same, err := loadPersistentKey(other, hex.EncodeToString(first), false); err != nil || !bytes.Equal(same, first) {
		t.Fatal("matching env override refused")
	}
	different := append([]byte(nil), first...)
	different[0] ^= 0x80
	if _, err = loadPersistentKey(other, hex.EncodeToString(different), true); err == nil {
		t.Fatal("fresh install accepted conflicting persistent key")
	}
	if _, err = loadPersistentKey(other, hex.EncodeToString(different), false); err == nil {
		t.Fatal("mismatching key override accepted")
	}
	if _, err = loadPersistentKey(other, "synthetic-invalid", false); err == nil {
		t.Fatal("malformed env accepted")
	}
	envOnly := filepath.Join(t.TempDir(), "master.key")
	if same, err := loadPersistentKey(envOnly, hex.EncodeToString(first), false); err != nil || !bytes.Equal(same, first) {
		t.Fatal("env-only key load failed")
	}
	if _, err = os.Lstat(envOnly); !os.IsNotExist(err) {
		t.Fatal("env override wrote key file")
	}
}
