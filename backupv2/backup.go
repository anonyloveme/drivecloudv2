// Package backupv2 is an isolated, unregistered backup protocol prototype.
// No live API, scheduler, Telegram adapter, key persistence or restore promotion
// is wired here. Never substitute legacy upload/delete helpers for Store.
package backupv2

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/crypto/hkdf"
)

const Version = 2
const maxChunk = 32 << 20
const maxParts = 4096
const maxManifest = 4 << 20
const maxDatabase = int64(32) << 30

var (
	ErrInvalid   = errors.New("invalid_backup")
	ErrScope     = errors.New("storage_scope_mismatch")
	ErrIntegrity = errors.New("backup_integrity_failed")
	ErrStorage   = errors.New("backup_storage_failed")
	ErrDisk      = errors.New("backup_staging_failed")
	ErrKey       = errors.New("backup_key_invalid")
	// Only a storage adapter that proves no message was written may return
	// ErrNotWritten. All other failures are uncertain, and must not be retried.
	ErrNotWritten      = errors.New("backup_write_definitively_not_sent")
	ErrUncertainCommit = errors.New("backup_manifest_outcome_uncertain")
)

type Scope struct {
	OwnerID   string // independently generated installation/admin recovery identity
	AccountID int64
	PeerKind  string
	PeerID    int64
}

func validHex(s string, n int) bool {
	d, e := hex.DecodeString(s)
	return e == nil && len(d) == n && hex.EncodeToString(d) == s
}
func (s Scope) valid() bool {
	if !validHex(s.OwnerID, 16) || s.AccountID <= 0 || s.PeerID <= 0 {
		return false
	}
	return s.PeerKind == "channel" || s.PeerKind == "chat" || s.PeerKind == "self" && s.PeerID == s.AccountID
}

type Ref struct {
	MessageID  int64
	DocumentID int64
}

func (r Ref) valid() bool { return r.MessageID > 0 && r.DocumentID > 0 }

// Store must be a pinned verified storage adapter, returning only the exact
// account/peer/message/document and independent marker requested. It must
// enforce maxBytes BEFORE reading/writing remote content, honor context,
// stop on generation changes, and never search by numeric ID alone.
// No deletion/listing capability is exposed to the protocol.
type Store interface {
	CurrentScope(context.Context) (Scope, error)
	Put(context.Context, Scope, string, []byte) (Ref, error)
	Get(context.Context, Scope, Ref, string, int) ([]byte, error)
}
type Limits struct {
	ChunkBytes    int
	DatabaseBytes int64
	Timeout       time.Duration
	CallTimeout   time.Duration
}

func DefaultLimits() Limits { return Limits{8 << 20, maxDatabase, 2 * time.Hour, 3 * time.Minute} }
func (l Limits) valid() bool {
	return l.ChunkBytes >= 1024 && l.ChunkBytes <= maxChunk && l.DatabaseBytes > 0 && l.DatabaseBytes <= maxDatabase && l.DatabaseBytes <= int64(l.ChunkBytes)*maxParts && l.Timeout > 0 && l.Timeout <= 2*time.Hour && l.CallTimeout > 0 && l.CallTimeout <= 5*time.Minute && l.CallTimeout <= l.Timeout
}

// Receipt contains no key. Persist this scoped authenticated-manifest locator
// independently of the source DB for disaster recovery. Never log it broadly.
type Receipt struct {
	Version int
	ID      string
	Scope   Scope
	Ref     Ref
	Bytes   int
	SHA256  string
}
type part struct {
	Index        int
	Ref          Ref
	Bytes        int
	CipherBytes  int
	SHA256       string
	CipherSHA256 string
}
type manifest struct {
	Version             int
	ID                  string
	Scope               Scope
	CreatedAt           int64
	FileCount           int64
	ReferencedFileBytes int64
	TotalBytes          int64
	ChunkBytes          int
	SHA256              string
	MasterKey           []byte // present ONLY inside the encrypted authenticated manifest
	Parts               []part
}

func GenerateRecoveryKey() ([]byte, error) {
	k := make([]byte, 32)
	if _, e := io.ReadFull(rand.Reader, k); e != nil {
		return nil, ErrKey
	}
	return k, nil
}
func newID() (string, error) {
	var b [16]byte
	if _, e := io.ReadFull(rand.Reader, b[:]); e != nil {
		return "", ErrInvalid
	}
	return hex.EncodeToString(b[:]), nil
}
func keyOK(k []byte) bool {
	if len(k) != 32 {
		return false
	}
	var zero [32]byte
	return !hmac.Equal(k, zero[:])
}
func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func marker(id string, i int) string {
	if i < 0 {
		return "drivecloud-backup-v2-" + id + "-manifest"
	}
	return fmt.Sprintf("drivecloud-backup-v2-%s-part-%04d", id, i)
}
func aead(key []byte, id, purpose string) (cipher.AEAD, error) {
	if !keyOK(key) || !validHex(id, 16) {
		return nil, ErrKey
	}
	var derived [32]byte
	salt, _ := hex.DecodeString(id)
	if _, e := io.ReadFull(hkdf.New(sha256.New, key, salt, []byte("drivecloud/backup/v2/"+purpose)), derived[:]); e != nil {
		return nil, ErrKey
	}
	b, e := aes.NewCipher(derived[:])
	clear(derived[:])
	if e != nil {
		return nil, ErrKey
	}
	return cipher.NewGCM(b)
}
func aad(id string, s Scope, index int) []byte {
	// Fixed typed JSON construction binds installation owner, Telegram account,
	// peer type/ID, backup ID, version, and ordered part index (manifest = -1).
	b, _ := json.Marshal(struct {
		Version int
		ID      string
		Scope   Scope
		Index   int
	}{Version, id, s, index})
	return b
}
func encrypt(a cipher.AEAD, plain, ad []byte) ([]byte, error) {
	nonce := make([]byte, a.NonceSize())
	if _, e := io.ReadFull(rand.Reader, nonce); e != nil {
		return nil, ErrKey
	}
	return a.Seal(nonce, nonce, plain, ad), nil
}
func decrypt(a cipher.AEAD, encrypted, ad []byte) ([]byte, error) {
	n := a.NonceSize()
	if len(encrypted) < n+a.Overhead() {
		return nil, ErrIntegrity
	}
	out, e := a.Open(nil, encrypted[:n], encrypted[n:], ad)
	if e != nil {
		return nil, ErrIntegrity
	}
	return out, nil
}
func scoped(ctx context.Context, st Store, scope Scope, l Limits) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if st == nil || !scope.valid() {
		return ErrScope
	}
	c, cancel := context.WithTimeout(ctx, l.CallTimeout)
	defer cancel()
	actual, e := st.CurrentScope(c)
	if e != nil || actual != scope || c.Err() != nil {
		return ErrScope
	}
	return nil
}
func getExact(ctx context.Context, st Store, s Scope, r Ref, name string, size int, expected string, l Limits) ([]byte, error) {
	if !r.valid() || size <= 0 || size > maxChunk+32 || !validHex(expected, 32) {
		return nil, ErrInvalid
	}
	if e := scoped(ctx, st, s, l); e != nil {
		return nil, e
	}
	c, cancel := context.WithTimeout(ctx, l.CallTimeout)
	data, e := st.Get(c, s, r, name, size)
	timed := c.Err()
	cancel()
	if e != nil || timed != nil {
		return nil, ErrStorage
	}
	if e := scoped(ctx, st, s, l); e != nil {
		return nil, e
	}
	if len(data) != size || hash(data) != expected {
		return nil, ErrIntegrity
	}
	return data, nil
}
func putVerified(ctx context.Context, st Store, s Scope, name string, data []byte, l Limits) (Ref, error) {
	var zero Ref
	for attempt := 0; attempt < 2; attempt++ {
		if e := scoped(ctx, st, s, l); e != nil {
			return zero, e
		}
		c, cancel := context.WithTimeout(ctx, l.CallTimeout)
		r, e := st.Put(c, s, name, data)
		timed := c.Err()
		cancel()
		if e != nil || timed != nil {
			if errors.Is(e, ErrNotWritten) && timed == nil && attempt == 0 {
				continue
			}
			return zero, ErrStorage // uncertain: never resend or delete
		}
		if !r.valid() {
			return zero, ErrStorage
		}
		if _, e := getExact(ctx, st, s, r, name, len(data), hash(data), l); e != nil {
			return zero, e
		}
		return r, nil
	}
	return zero, ErrStorage
}

// Create accepts only a validated staged SQLite snapshot, never a live DB
// filename. Each ciphertext part is uploaded and read back for exact hash
// verification; only then is the authenticated encrypted manifest committed.
// No receipt is returned on partial failure. Unknown write results are
// preserved for later review, never retried blindly or remotely deleted.
func Create(ctx context.Context, st Store, s Scope, snapshot *Stage, masterKey, recoveryKey []byte, l Limits) (Receipt, error) {
	id, e := newID()
	if e != nil {
		return Receipt{}, e
	}
	return createWithID(ctx, st, s, snapshot, masterKey, recoveryKey, l, id)
}
func createWithID(ctx context.Context, st Store, s Scope, snapshot *Stage, masterKey, recoveryKey []byte, l Limits, id string) (Receipt, error) {
	if !validHex(id, 16) {
		return Receipt{}, ErrInvalid
	}
	var zero Receipt
	if !l.valid() || snapshot == nil || !snapshot.snapshotReady || !s.valid() {
		return zero, ErrInvalid
	}
	if !keyOK(masterKey) || !keyOK(recoveryKey) || hmac.Equal(masterKey, recoveryKey) {
		return zero, ErrKey
	}
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	if e := snapshot.validate(ctx, snapshotName, masterKey, l.DatabaseBytes); e != nil {
		return zero, e
	}
	if e := scoped(ctx, st, s, l); e != nil {
		return zero, e
	}
	f, e := snapshot.root.Open(snapshotName)
	if e != nil {
		return zero, ErrDisk
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > l.DatabaseBytes {
		return zero, ErrDisk
	}

	a, e := aead(recoveryKey, id, "parts")
	if e != nil {
		return zero, e
	}
	ma, e := aead(recoveryKey, id, "manifest")
	if e != nil {
		return zero, e
	}
	files, referencedBytes, e := snapshot.counts(ctx, snapshotName)
	if e != nil {
		return zero, e
	}
	m := manifest{Version: Version, ID: id, Scope: s, CreatedAt: snapshot.snapshotAt, FileCount: files, ReferencedFileBytes: referencedBytes, TotalBytes: info.Size(), ChunkBytes: l.ChunkBytes, MasterKey: bytes.Clone(masterKey)}
	defer clear(m.MasterKey)
	whole := sha256.New()
	buf := make([]byte, l.ChunkBytes)
	defer clear(buf)
	refs := make(map[Ref]bool)
	messages := make(map[int64]bool)
	documents := make(map[int64]bool)
	remaining := m.TotalBytes
	for i := 0; remaining > 0; i++ {
		if i >= maxParts {
			return zero, ErrInvalid
		}
		if e := ctx.Err(); e != nil {
			return zero, e
		}
		n := int(min(int64(l.ChunkBytes), remaining))
		if _, e := io.ReadFull(f, buf[:n]); e != nil {
			return zero, ErrDisk
		}
		p := buf[:n]
		whole.Write(p)
		enc, e := encrypt(a, p, aad(id, s, i))
		if e != nil {
			return zero, e
		}
		r, e := putVerified(ctx, st, s, marker(id, i), enc, l)
		if e != nil {
			return zero, e
		}
		if refs[r] || messages[r.MessageID] || documents[r.DocumentID] {
			return zero, ErrIntegrity
		}
		refs[r] = true
		messages[r.MessageID] = true
		documents[r.DocumentID] = true
		m.Parts = append(m.Parts, part{Index: i, Ref: r, Bytes: n, CipherBytes: len(enc), SHA256: hash(p), CipherSHA256: hash(enc)})
		remaining -= int64(n)
	}
	var extra [1]byte
	if n, e := f.Read(extra[:]); n != 0 || e != io.EOF {
		return zero, ErrDisk
	}
	m.SHA256 = hex.EncodeToString(whole.Sum(nil))
	plain, e := json.Marshal(m)
	if e != nil || len(plain) > maxManifest {
		return zero, ErrInvalid
	}
	defer clear(plain)
	sealed, e := encrypt(ma, plain, aad(id, s, -1))
	if e != nil {
		return zero, e
	}
	// Last document only: unknown commit outcome deliberately returns no receipt.
	r, e := putVerified(ctx, st, s, marker(id, -1), sealed, l)
	if e != nil || refs[r] || messages[r.MessageID] || documents[r.DocumentID] {
		return zero, ErrUncertainCommit
	}
	return Receipt{Version: Version, ID: id, Scope: s, Ref: r, Bytes: len(sealed), SHA256: hash(sealed)}, nil
}
func readManifest(ctx context.Context, st Store, s Scope, receipt Receipt, key []byte, l Limits) (manifest, error) {
	var m manifest
	if !l.valid() || !keyOK(key) || !s.valid() || receipt.Scope != s || receipt.Version != Version || !validHex(receipt.ID, 16) || receipt.Bytes > maxManifest+32 || !receipt.Ref.valid() {
		return m, ErrInvalid
	}
	a, e := aead(key, receipt.ID, "manifest")
	if e != nil {
		return m, e
	}
	enc, e := getExact(ctx, st, s, receipt.Ref, marker(receipt.ID, -1), receipt.Bytes, receipt.SHA256, l)
	if e != nil {
		return m, e
	}
	p, e := decrypt(a, enc, aad(receipt.ID, s, -1))
	if e != nil {
		return m, e
	}
	defer clear(p)
	if len(p) > maxManifest {
		return m, ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(p))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&m); e != nil {
		return manifest{}, ErrInvalid
	}
	var extra any
	if e = dec.Decode(&extra); e != io.EOF {
		return manifest{}, ErrInvalid
	}
	if m.Version != Version || m.ID != receipt.ID || m.Scope != s || m.CreatedAt <= 0 || m.FileCount < 0 || m.ReferencedFileBytes < 0 || !keyOK(m.MasterKey) || hmac.Equal(m.MasterKey, key) || m.TotalBytes <= 0 || m.TotalBytes > l.DatabaseBytes || m.ChunkBytes < 1024 || m.ChunkBytes > l.ChunkBytes || !validHex(m.SHA256, 32) || len(m.Parts) == 0 || len(m.Parts) > maxParts || int64(len(m.Parts)) != (m.TotalBytes+int64(m.ChunkBytes)-1)/int64(m.ChunkBytes) {
		clear(m.MasterKey)
		return manifest{}, ErrInvalid
	}
	remaining := m.TotalBytes
	messages := map[int64]bool{receipt.Ref.MessageID: true}
	documents := map[int64]bool{receipt.Ref.DocumentID: true}
	for i, p := range m.Parts {
		want := int(min(int64(m.ChunkBytes), remaining))
		if p.Index != i || !p.Ref.valid() || messages[p.Ref.MessageID] || documents[p.Ref.DocumentID] || p.Bytes != want || p.CipherBytes != want+28 || !validHex(p.SHA256, 32) || !validHex(p.CipherSHA256, 32) {
			clear(m.MasterKey)
			return manifest{}, ErrInvalid
		}
		messages[p.Ref.MessageID] = true
		documents[p.Ref.DocumentID] = true
		remaining -= int64(want)
	}
	if remaining != 0 {
		clear(m.MasterKey)
		return manifest{}, ErrInvalid
	}
	return m, nil
}

// Restore verifies the committed manifest, scope, sequence, per-part AEAD/hash,
// full DB hash, SQLite integrity/schema/FKs, and original DB key, into a fresh
// private staging file. There is intentionally no live apply/restart function.
// The authenticated original master key is returned to the privileged caller
// in memory only; never expose through HTTP/logs or attach next to ciphertext.
func Restore(ctx context.Context, st Store, s Scope, receipt Receipt, key []byte, stage *Stage, l Limits) ([]byte, error) {
	if stage == nil || stage.snapshotReady || stage.restoreReady || !l.valid() {
		return nil, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	m, e := readManifest(ctx, st, s, receipt, key, l)
	if e != nil {
		return nil, e
	}
	defer clear(m.MasterKey)
	if e = stage.checkCapacity(m.TotalBytes); e != nil {
		return nil, e
	}
	a, e := aead(key, m.ID, "parts")
	if e != nil {
		return nil, e
	}
	f, e := stage.root.OpenFile(restoreName, osCreateExclusive, 0600)
	if e != nil {
		return nil, ErrDisk
	}
	good := false
	defer func() {
		_ = f.Close()
		if !good {
			_ = stage.root.Remove(restoreName)
		}
	}()
	whole := sha256.New()
	for _, p := range m.Parts {
		enc, e := getExact(ctx, st, s, p.Ref, marker(m.ID, p.Index), p.CipherBytes, p.CipherSHA256, l)
		if e != nil {
			return nil, e
		}
		bytes, e := decrypt(a, enc, aad(m.ID, s, p.Index))
		if e != nil {
			return nil, e
		}
		if len(bytes) != p.Bytes || hash(bytes) != p.SHA256 {
			clear(bytes)
			return nil, ErrIntegrity
		}
		whole.Write(bytes)
		n, e := f.Write(bytes)
		clear(bytes)
		if e != nil || n != p.Bytes {
			return nil, ErrDisk
		}
	}
	if hex.EncodeToString(whole.Sum(nil)) != m.SHA256 {
		return nil, ErrIntegrity
	}
	if e := scoped(ctx, st, s, l); e != nil {
		return nil, e
	}
	if e := f.Sync(); e != nil {
		return nil, ErrDisk
	}
	if e := f.Close(); e != nil {
		return nil, ErrDisk
	}
	if e := stage.validate(ctx, restoreName, m.MasterKey, l.DatabaseBytes); e != nil {
		return nil, e
	}
	if e := scoped(ctx, st, s, l); e != nil {
		return nil, e
	}
	files, referencedBytes, e := stage.counts(ctx, restoreName)
	if e != nil || files != m.FileCount || referencedBytes != m.ReferencedFileBytes {
		return nil, ErrIntegrity
	}
	stage.restoreReady = true
	good = true
	return bytes.Clone(m.MasterKey), nil
}

// Summary is the allowlisted catalog projection, not a file-content inventory.
// InspectManifest authenticates only the committed manifest on demand; the
// caller must not claim a fresh complete restore check until Restore succeeds.
type Summary struct {
	ID                  string
	SnapshotTime        int64
	DatabaseBytes       int64
	MetadataFiles       int64
	ReferencedFileBytes int64
	PartCount           int
}

func InspectManifest(ctx context.Context, st Store, s Scope, r Receipt, key []byte, l Limits) (Summary, error) {
	if !l.valid() {
		return Summary{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, l.Timeout)
	defer cancel()
	m, e := readManifest(ctx, st, s, r, key, l)
	if e != nil {
		return Summary{}, e
	}
	defer clear(m.MasterKey)
	return Summary{ID: m.ID, SnapshotTime: m.CreatedAt, DatabaseBytes: m.TotalBytes, MetadataFiles: m.FileCount, ReferencedFileBytes: m.ReferencedFileBytes, PartCount: len(m.Parts)}, nil
}
func (l Limits) Valid() bool { return l.valid() }
