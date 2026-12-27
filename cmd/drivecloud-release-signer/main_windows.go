//go:build windows

// Standalone operator tool. Never bundle or invoke this executable from the VPS,
// HTTP server, updater daemon, CI, browser, or a command constructed by them.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"strings"
	"telecloud/updater"
	"time"
)

const repo = "anonyloveme/drivecloudv2"

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type proof struct {
	PublicKey   string `json:"ed25519_public_b64"`
	Fingerprint string `json:"sha256"`
}

func (v *vault) public() (proof, error) {
	k, e := v.key()
	if e != nil {
		return proof{}, e
	}
	defer clear(k)
	pub := k.Public().(ed25519.PublicKey)
	return proof{base64.StdEncoding.EncodeToString(pub), hash(pub)}, nil
}
func receipt(n uint64) string { return fmt.Sprintf("approved-%016d.json", n) }
func inspectManifest(b []byte, old *updater.Manifest, now time.Time) (m updater.Manifest, e error) {
	if len(b) == 0 || len(b) > updater.MaxManifestBytes || updater.CanonicalDecode(b, &m) != nil || m.Repository != repo || m.Channel != updater.Channel || m.Product != updater.Product || len(m.Artifacts) != 1 || m.Artifacts[0].Arch != "arm64" || m.FromSchema != m.ToSchema || m.MigrationSHA != "" || !m.BackwardCompatible {
		return m, bad
	}
	p := updater.Policy{Repository: repo, Channel: "stable", Architecture: "arm64"}
	if old == nil {
		if m.Sequence != 1 || m.Version != "2.0.0" || m.MinimumSequence != 1 {
			return m, bad
		}
		p.InstalledSequence = 1
		p.InstalledVersion = m.Version
		p.InstalledCommit = m.Commit
	} else {
		if m.Sequence != old.Sequence+1 || m.MinimumSequence > old.Sequence || m.FromSchema != old.ToSchema {
			return m, bad
		}
		p.InstalledSequence = old.Sequence
		p.InstalledVersion = old.Version
		p.InstalledCommit = old.Commit
	}
	if _, e = updater.ValidateManifest(m, p, now); e != nil {
		return m, bad
	}
	return m, nil
}
func (v *vault) sign(b []byte, expectedFP, expectedDigest string, now time.Time) ([]byte, error) {
	if expectedDigest != hash(b) {
		return nil, bad
	}
	k, e := v.key()
	if e != nil {
		return nil, bad
	}
	defer clear(k)
	pub := k.Public().(ed25519.PublicKey)
	if hash(pub) != expectedFP {
		return nil, bad
	}
	files, e := os.ReadDir(v.path)
	if e != nil || len(files) > 100000 {
		return nil, bad
	}
	count := 0
	for _, f := range files {
		if f.Name() == keyName || f.Name() == "signer.lock" {
			continue
		}
		if !strings.HasPrefix(f.Name(), "approved-") || !strings.HasSuffix(f.Name(), ".json") {
			return nil, bad
		}
		count++
	}
	var prev *updater.Manifest
	var lastRaw, lastSig []byte
	for n := uint64(1); n <= uint64(count); n++ {
		data, e := v.get(receipt(n), updater.MaxEnvelopeBytes)
		if e != nil {
			return nil, bad
		}
		var env updater.Envelope
		if updater.CanonicalDecode(data, &env) != nil {
			return nil, bad
		}
		raw, e := base64.StdEncoding.Strict().DecodeString(env.ManifestB64)
		if e != nil || base64.StdEncoding.EncodeToString(raw) != env.ManifestB64 {
			return nil, bad
		}
		sig, e := base64.StdEncoding.Strict().DecodeString(env.SignatureB64)
		if e != nil || base64.StdEncoding.EncodeToString(sig) != env.SignatureB64 || !ed25519.Verify(pub, updater.SigningMessage(raw), sig) {
			return nil, bad
		}
		var p updater.Manifest
		if updater.CanonicalDecode(raw, &p) != nil {
			return nil, bad
		}
		m, e := inspectManifest(raw, prev, time.Unix(p.IssuedUnix, 0))
		if e != nil || m.Sequence != n {
			return nil, bad
		}
		prev = &m
		lastRaw = raw
		lastSig = sig
	}
	if prev != nil && bytes.Equal(lastRaw, b) {
		if now.Unix() >= prev.ExpiresUnix || prev.IssuedUnix > now.Add(5*time.Minute).Unix() {
			return nil, bad
		}
		return lastSig, nil
	}
	m, e := inspectManifest(b, prev, now)
	if e != nil {
		return nil, bad
	}
	sig := ed25519.Sign(k, updater.SigningMessage(b))
	raw, e := json.Marshal(updater.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(b), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
	if e != nil {
		return nil, bad
	}
	// Immutable receipt and FlushFileBuffers precede exporting the public signature.
	if e = v.put(receipt(m.Sequence), raw); e != nil {
		return nil, bad
	}
	return sig, nil
}
func safePublicPath(p, keydir string) (string, error) {
	a, e := filepath.Abs(p)
	if e != nil || !localPath(a) || strings.EqualFold(a, keydir) || strings.HasPrefix(strings.ToLower(a), strings.ToLower(keydir)+"\\") {
		return "", bad
	}
	for x := a; ; x = filepath.Dir(x) {
		if i, e := os.Lstat(x); e == nil && i.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return "", bad
		} else if e != nil && !(x == a && os.IsNotExist(e)) {
			return "", bad
		}
		if x == filepath.Dir(x) {
			break
		}
	}
	return a, nil
}
func run(args []string, base string, out io.Writer, now time.Time) error {
	if len(args) == 1 && (args[0] == "public" || args[0] == "enroll-new-key") {
		init := args[0] == "enroll-new-key"
		v, e := openVault(base, init)
		if e != nil {
			return bad
		}
		defer v.close()
		if init && v.enroll() != nil {
			return bad
		}
		p, e := v.public()
		if e != nil {
			return bad
		}
		return json.NewEncoder(out).Encode(p)
	}
	if len(args) != 5 || args[0] != "sign" {
		return bad
	}
	v, e := openVault(base, false)
	if e != nil {
		return bad
	}
	defer v.close()
	in, e := safePublicPath(args[3], v.path)
	if e != nil {
		return bad
	}
	dest, e := safePublicPath(args[4], v.path)
	if e != nil {
		return bad
	}
	f, e := os.Open(in)
	if e != nil {
		return bad
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() <= 0 || s.Size() > updater.MaxManifestBytes {
		return bad
	}
	b, e := io.ReadAll(io.LimitReader(f, updater.MaxManifestBytes+1))
	if e != nil || int64(len(b)) != s.Size() {
		return bad
	}
	sig, e := v.sign(b, args[1], args[2], now)
	if e != nil {
		return bad
	}
	sf, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return bad
	}
	n, e := sf.Write(sig)
	if e == nil && n == len(sig) {
		e = sf.Sync()
	} else if e == nil {
		e = io.ErrShortWrite
	}
	ce := sf.Close()
	if e != nil || ce != nil {
		return bad
	}
	return nil
}
func main() {
	base, e := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if e != nil || run(os.Args[1:], base, os.Stdout, time.Now()) != nil {
		fmt.Fprintln(os.Stderr, "Offline signer refused the operation. No private key was exported.")
		os.Exit(1)
	}
}
