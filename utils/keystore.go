package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/hkdf"
)

const (
	masterKeyEnv  = "TELECLOUD_MASTER_KEY"
	encPrefixV1   = "enc:v1:"
	keyByteLen    = 32
	gcmNonceBytes = 12
)

var (
	masterKey     []byte
	masterKeyOnce sync.Once
	masterKeyErr  error
)

// LoadMasterKey loads the persistent key. Only a genuinely absent key file
// with no existing-database guard may be created; an invalid existing key
// is never replaced. Main startup calls LoadExistingMasterKey for existing DBs.
func LoadMasterKey() ([]byte, error) { return loadMasterKey(true) }

// LoadExistingMasterKey prohibits key generation, including a missing file.
// If both a persistent file and env override exist, both must decode to the
// same bytes. The caller must then authenticate existing encrypted records.
func LoadExistingMasterKey() ([]byte, error) { return loadMasterKey(false) }

func loadMasterKey(allowNew bool) ([]byte, error) {
	masterKeyOnce.Do(func() {
		keyFile, err := masterKeyPath()
		if err != nil {
			masterKeyErr = err
			return
		}
		masterKey, masterKeyErr = loadPersistentKey(keyFile, strings.TrimSpace(os.Getenv(masterKeyEnv)), allowNew)
	})
	if masterKeyErr != nil {
		return nil, masterKeyErr
	}
	return masterKey, nil
}

// Keep the existing application's path precedence for deployed V1/V2.
func masterKeyPath() (string, error) {
	for _, dir := range []string{"/app/data", "data"} {
		if fi, err := os.Stat(dir); err == nil {
			if !fi.IsDir() {
				return "", errors.New("master key directory invalid")
			}
			return filepath.Join(dir, "master.key"), nil
		} else if !os.IsNotExist(err) {
			return "", errors.New("master key directory inaccessible")
		}
	}
	dbPath := strings.TrimSpace(os.Getenv("DATABASE_PATH"))
	if dbPath != "" {
		return filepath.Join(filepath.Dir(dbPath), "master.key"), nil
	}
	return filepath.Join("data", "master.key"), nil
}

func readPersistentKey(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, os.ErrNotExist
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > 4096 {
		return nil, errors.New("existing master key is invalid or inaccessible")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("existing master key is unreadable")
	}
	defer func() {
		for i := range data {
			data[i] = 0
		}
	}()
	k, err := decodeKey(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, errors.New("existing master key has invalid format")
	}
	return k, nil
}

func loadPersistentKey(path, override string, allowNew bool) ([]byte, error) {
	if override != "" {
		key, err := decodeKey(override)
		if err != nil {
			return nil, errors.New("configured master key has invalid format")
		}
		// Even on a fresh DB, do not create an installation whose key override
		// conflicts with a persistent key and fails on the next restart.
		{
			disk, derr := readPersistentKey(path)
			if derr == nil {
				equal := subtle.ConstantTimeCompare(key, disk) == 1
				for i := range disk {
					disk[i] = 0
				}
				if !equal {
					for i := range key {
						key[i] = 0
					}
					return nil, errors.New("configured and persistent master keys differ")
				}
			} else if !os.IsNotExist(derr) {
				return nil, errors.New("persistent master key cannot be verified")
			}
		}
		return key, nil
	}
	k, err := readPersistentKey(path)
	if err == nil {
		return k, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if !allowNew {
		return nil, errors.New("existing database requires its original master key")
	}
	// Exclusive creation avoids truncating a key if a concurrent process won.
	k = make([]byte, keyByteLen)
	if _, err = io.ReadFull(rand.Reader, k); err != nil {
		return nil, errors.New("master key generation failed")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, errors.New("master key directory creation failed")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("master key exclusive creation failed")
	}
	_, werr := f.WriteString(hex.EncodeToString(k))
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return nil, errors.New("master key creation incomplete; manual review required")
	}
	log.Println("[MasterKey] Created a new key for a fresh installation")
	return k, nil
}

// MasterKeyLoaded reports whether a master key has been successfully loaded.
func MasterKeyLoaded() bool {
	return masterKey != nil
}

func decodeKey(raw string) ([]byte, error) {
	if b, err := hex.DecodeString(raw); err == nil && len(b) == keyByteLen {
		return b, nil
	}
	for _, dec := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := dec.DecodeString(raw); err == nil && len(b) == keyByteLen {
			return b, nil
		}
	}
	return nil, fmt.Errorf("expected 32 bytes encoded as hex(64 chars) or base64")
}

// DeriveSubKey returns a 32-byte sub-key derived from the master key using HKDF-SHA256
// with the given label as the info parameter. Useful for separating concerns (HMAC vs AEAD vs ...).
func DeriveSubKey(label string) ([]byte, error) {
	mk, err := LoadMasterKey()
	if err != nil {
		return nil, err
	}
	r := hkdf.New(sha256.New, mk, nil, []byte(label))
	out := make([]byte, 32)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, err
	}
	return out, nil
}

// EncryptAEAD encrypts plaintext with AES-256-GCM using the master key.
// Output layout: nonce(12) || ciphertext || tag(16).
func EncryptAEAD(plaintext []byte) ([]byte, error) {
	mk, err := LoadMasterKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(mk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, nil)
	out := make([]byte, 0, len(nonce)+len(ct))
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

// DecryptAEAD reverses EncryptAEAD.
func DecryptAEAD(blob []byte) ([]byte, error) {
	if len(blob) < gcmNonceBytes+16 {
		return nil, errors.New("ciphertext too short")
	}
	mk, err := LoadMasterKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(mk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := blob[:gcm.NonceSize()]
	ct := blob[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, nil)
}

// EncryptString returns "enc:v1:<base64(EncryptAEAD(s))>".
func EncryptString(s string) (string, error) {
	enc, err := EncryptAEAD([]byte(s))
	if err != nil {
		return "", err
	}
	return encPrefixV1 + base64.RawStdEncoding.EncodeToString(enc), nil
}

// DecryptString reverses EncryptString. Values without the "enc:v1:" prefix are
// returned as-is (so callers can read legacy plaintext rows; auto-migration is
// responsible for re-encrypting them).
func DecryptString(s string) (string, error) {
	if !strings.HasPrefix(s, encPrefixV1) {
		return s, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(s, encPrefixV1))
	if err != nil {
		return "", err
	}
	plain, err := DecryptAEAD(raw)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// IsEncryptedString reports whether s carries the encryption prefix.
func IsEncryptedString(s string) bool {
	return strings.HasPrefix(s, encPrefixV1)
}
