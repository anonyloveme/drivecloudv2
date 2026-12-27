// Offline release packaging. No network, private signing keys or publication.
// Usage: prepare POLICY SPEC RAW_ELF NEW_OUTPUT_DIR; seal POLICY MANIFEST RAW_64B_SIGNATURE RAW_ELF NEW_ENVELOPE.
// The signer must sign signing-input.bin, not its hash and not manifest.json.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"telecloud/updater"
	"time"
)

var invalid = errors.New("invalid release input")

type spec struct {
	Version  string   `json:"version"`
	Sequence uint64   `json:"sequence"`
	Commit   string   `json:"commit"`
	Issued   int64    `json:"issued_unix"`
	Expires  int64    `json:"expires_unix"`
	Notes    []string `json:"notes"`
}

func small(path string, n int64) ([]byte, error) {
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() || s.Size() <= 0 || s.Size() > n {
		return nil, invalid
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, invalid
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, n+1))
	if e != nil || int64(len(b)) > n {
		return nil, invalid
	}
	return b, nil
}
func output(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return invalid
	}
	n, e := f.Write(b)
	if e == nil && n == len(b) {
		e = f.Sync()
	} else if e == nil {
		e = io.ErrShortWrite
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return invalid
	}
	return nil
}
func fileArtifact(path, arch string) (updater.Artifact, error) {
	var a updater.Artifact
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() || s.Size() < 64 || s.Size() > updater.MaxArtifactBytes || filepath.Base(path) != "drivecloud-v2-linux-"+arch {
		return a, invalid
	}
	f, e := os.Open(path)
	if e != nil {
		return a, invalid
	}
	defer f.Close()
	elfFile, e := elf.NewFile(f)
	if e != nil || elfFile.Class != elf.ELFCLASS64 || elfFile.Data != elf.ELFDATA2LSB || !(elfFile.Type == elf.ET_EXEC || elfFile.Type == elf.ET_DYN) || !((arch == "arm64" && elfFile.Machine == elf.EM_AARCH64) || (arch == "amd64" && elfFile.Machine == elf.EM_X86_64)) {
		return a, invalid
	}
	info, e := buildinfo.Read(f)
	if e != nil || info.Main.Path != "telecloud" {
		return a, invalid
	}
	settings := map[string]string{}
	for _, p := range info.Settings {
		settings[p.Key] = p.Value
	}
	if settings["GOOS"] != "linux" || settings["GOARCH"] != arch || settings["CGO_ENABLED"] != "0" {
		return a, invalid
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, updater.MaxArtifactBytes+1))
	if e != nil || n != s.Size() {
		return a, invalid
	}
	return updater.Artifact{OS: "linux", Arch: arch, Name: filepath.Base(path), Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
func run(args []string, now time.Time) error {
	if len(args) > 0 && (args[0] == "prepare-bootstrap" || args[0] == "seal-bootstrap") {
		return bootstrap(args, now)
	}
	if len(args) != 5 && len(args) != 6 {
		return invalid
	}
	pbytes, e := small(args[1], 16384)
	if e != nil {
		return invalid
	}
	p, e := updater.DecodePolicy(pbytes)
	if e != nil {
		return invalid
	}
	switch args[0] {
	case "prepare":
		if len(args) != 5 {
			return invalid
		}
		raw, e := small(args[2], 16384)
		if e != nil {
			return e
		}
		compact := new(bytes.Buffer)
		if json.Compact(compact, raw) != nil {
			return invalid
		}
		var s spec
		if updater.CanonicalDecode(compact.Bytes(), &s) != nil {
			return invalid
		}
		if s.Sequence <= p.InstalledSequence {
			return invalid
		}
		a, e := fileArtifact(args[3], p.Architecture)
		if e != nil {
			return e
		}
		m := updater.Manifest{Product: updater.Product, Repository: p.Repository, Channel: updater.Channel, Sequence: s.Sequence, ReleaseID: fmt.Sprintf("drivecloud-v2-%d-%s", s.Sequence, s.Version), Version: s.Version, Commit: s.Commit, IssuedUnix: s.Issued, ExpiresUnix: s.Expires, MinimumSequence: p.InstalledSequence, FromSchema: p.InstalledSchema, ToSchema: p.InstalledSchema, BackwardCompatible: true, Artifacts: []updater.Artifact{a}, Notes: s.Notes}
		if _, e = updater.ValidateManifest(m, p, now); e != nil {
			return invalid
		}
		manifest, e := json.Marshal(m)
		if e != nil {
			return invalid
		}
		out := args[4]
		if e = os.Mkdir(out, 0700); e != nil {
			return errors.New("output directory must not exist")
		}
		if e = output(filepath.Join(out, "manifest.json"), manifest); e != nil {
			return e
		}
		return output(filepath.Join(out, "signing-input.bin"), updater.SigningMessage(manifest))
	case "seal":
		if len(args) != 6 {
			return invalid
		}
		man, e := small(args[2], updater.MaxManifestBytes)
		if e != nil {
			return e
		}
		sig, e := small(args[3], ed25519.SignatureSize)
		if e != nil || len(sig) != ed25519.SignatureSize {
			return invalid
		}
		env, e := json.Marshal(updater.Envelope{ManifestB64: base64.StdEncoding.EncodeToString(man), SignatureB64: base64.StdEncoding.EncodeToString(sig)})
		if e != nil {
			return invalid
		}
		ver, e := updater.VerifyEnvelope(env, p, updater.Floor{Sequence: p.InstalledSequence, Hash: p.InstalledManifestSHA, Version: p.InstalledVersion}, now)
		if e != nil || ver.Manifest().Sequence <= p.InstalledSequence || !ver.Compatible(p) || ver.Manifest().ToSchema != p.InstalledSchema {
			return invalid
		}
		a, e := fileArtifact(args[4], p.Architecture)
		if e != nil || a != ver.Artifact() {
			return invalid
		}
		return output(args[5], env)
	default:
		return invalid
	}
}
func main() {
	if e := run(os.Args[1:], time.Now()); e != nil {
		fmt.Fprintln(os.Stderr, "Release preparation failed; check trusted policy, reviewed commit, stable version and immutable artifact. No release was published.")
		os.Exit(1)
	}
}
