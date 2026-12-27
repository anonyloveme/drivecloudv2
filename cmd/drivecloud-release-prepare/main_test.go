package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"telecloud/updater"
	"testing"
	"time"
)

func TestPrepareSealSyntheticSignerAndIndependentVerifier(t *testing.T) {
	// No real signer, feed, private data, or production contact. Compile a tiny
	// disposable ARM64 Go ELF; changing its bytes after review must reject seal.
	d := t.TempDir()
	path := func(s string) string { return filepath.Join(d, s) }
	write := func(s string, b []byte) {
		t.Helper()
		if e := os.WriteFile(path(s), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("go.mod", []byte("module telecloud\n\ngo 1.26.2\n"))
	write("main.go", []byte("package main\nfunc main() {}\n"))
	c := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-o", path("drivecloud-v2-linux-arm64"), ".")
	c.Dir = d
	c.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOPROXY=off", "GOWORK=off")
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatalf("fixture compilation: %v %s", e, b)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	defer clear(priv)
	now := time.Now()
	p := updater.Policy{Repository: "qa/fixture", Channel: "stable", PublicKey: base64.StdEncoding.EncodeToString(pub), InstalledSequence: 8, InstalledManifestSHA: strings.Repeat("a", 64), InstalledVersion: "2.0.0", InstalledCommit: strings.Repeat("b", 40), InstalledSchema: 1, Architecture: "arm64", UIOrigin: "https://fixture.invalid", StateDir: path("state")}
	pb, _ := json.Marshal(p)
	write("policy", pb)
	sp := spec{Version: "2.0.1", Sequence: 9, Commit: strings.Repeat("c", 40), Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), Notes: []string{"Fixture update"}}
	sb, _ := json.Marshal(sp)
	write("spec", sb)
	prep := []string{"prepare", path("policy"), path("spec"), path("drivecloud-v2-linux-arm64"), path("new")}
	if e := run(prep, now); e != nil {
		t.Fatal("prepare", e)
	}
	if run(prep, now) == nil {
		t.Fatal("overwrote output")
	}
	manifest, _ := os.ReadFile(path("new/manifest.json"))
	msg, _ := os.ReadFile(path("new/signing-input.bin"))
	if !bytes.Equal(msg, updater.SigningMessage(manifest)) {
		t.Fatal("wrong domain")
	}
	sig := ed25519.Sign(priv, msg)
	write("sig", sig)
	seal := []string{"seal", path("policy"), path("new/manifest.json"), path("sig"), path("drivecloud-v2-linux-arm64"), path("envelope")}
	if e := run(seal, now); e != nil {
		t.Fatal("seal", e)
	}
	env, _ := os.ReadFile(path("envelope"))
	v, e := updater.VerifyEnvelope(env, p, updater.Floor{Sequence: 8, Hash: p.InstalledManifestSHA, Version: p.InstalledVersion}, now)
	if e != nil || v.Manifest().Sequence != 9 {
		t.Fatal("independent verification", e)
	}
	seal[5] = path("rejected")
	sig[0] ^= 1
	write("sig", sig)
	if run(seal, now) == nil {
		t.Fatal("wrong signature accepted")
	}
	sig[0] ^= 1
	write("sig", sig)
	f, e := os.OpenFile(path("drivecloud-v2-linux-arm64"), os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.Write([]byte{0})
	_ = f.Close()
	if run(seal, now) == nil {
		t.Fatal("changed asset accepted")
	}
	if _, e = os.Stat(seal[5]); !os.IsNotExist(e) {
		t.Fatal("wrote rejected envelope")
	}
}
