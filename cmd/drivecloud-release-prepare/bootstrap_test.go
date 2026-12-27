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

func TestActualGenesisOnlyThenOrdinaryUpdate(t *testing.T) {
	d := t.TempDir()
	at := func(n string) string { return filepath.Join(d, n) }
	write := func(n string, b []byte) {
		t.Helper()
		if e := os.WriteFile(at(n), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	read := func(n string) []byte {
		t.Helper()
		b, e := os.ReadFile(at(n))
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	write("go.mod", []byte("module telecloud\n\ngo 1.26.2\n"))
	write("main.go", []byte("package main\nfunc main(){}"))
	c := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-o", at("drivecloud-v2-linux-arm64"), ".")
	c.Dir = d
	c.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOPROXY=off", "GOWORK=off")
	if b, e := c.CombinedOutput(); e != nil {
		t.Fatalf("synthetic ELF: %v %s", e, b)
	}
	now := time.Now()
	k, sk, _ := ed25519.GenerateKey(rand.Reader)
	defer clear(sk)
	pub := base64.StdEncoding.EncodeToString(k)
	s := spec{Version: "2.0.0", Sequence: 1, Commit: strings.Repeat("a", 40), Issued: now.Unix(), Expires: now.Add(time.Hour).Unix(), Notes: []string{"Fixture only"}}
	b, _ := json.Marshal(s)
	write("spec", b)
	prep := []string{"prepare-bootstrap", "2", at("spec"), at("drivecloud-v2-linux-arm64"), at("out")}
	if e := run(prep, now); e != nil {
		t.Fatal(e)
	}
	raw := read("out/manifest.json")
	if !bytes.Equal(updater.SigningMessage(raw), read("out/signing-input.bin")) {
		t.Fatal("wrong domain")
	}
	seal := []string{"seal-bootstrap", pub, at("out/manifest.json"), at("sig"), at("drivecloud-v2-linux-arm64"), at("env")}
	write("sig", make([]byte, 64))
	if run(seal, now) == nil {
		t.Fatal("unsigned accepted")
	}
	write("sig", ed25519.Sign(sk, updater.SigningMessage(raw)))
	if e := run(seal, now); e != nil {
		t.Fatal(e)
	}
	seal[5] = at("must-not-exist")
	kk, _, _ := ed25519.GenerateKey(rand.Reader)
	seal[1] = base64.StdEncoding.EncodeToString(kk)
	if run(seal, now) == nil {
		t.Fatal("other signer accepted")
	}
	seal[1] = pub
	dst := at("drivecloud-v2-linux-arm64")
	f, e := os.OpenFile(dst, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("x"))
	f.Close()
	if run(seal, now) == nil {
		t.Fatal("asset mismatch")
	}
	s.Sequence = 2
	s.Version = "2.0.1"
	b, _ = json.Marshal(s)
	write("spec", b)
	prep[4] = at("bad")
	if run(prep, now) == nil {
		t.Fatal("B as bootstrap accepted")
	}
}
