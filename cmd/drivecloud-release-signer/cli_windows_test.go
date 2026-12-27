//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCLIOutputGuardsAndReissuedHigherRelease(t *testing.T) {
	base := t.TempDir()
	cfg := t.TempDir()
	now := time.Now()
	var out bytes.Buffer
	if run([]string{"enroll-new-key"}, base, &out, now) != nil {
		t.Fatal("enroll")
	}
	var p proof
	if json.Unmarshal(out.Bytes(), &p) != nil {
		t.Fatal("public")
	}
	var last []byte
	for i := uint64(1); i <= 3; i++ {
		m := testManifest(i, now)
		if i == 3 {
			m.Commit = strings.Repeat("2", 40)
			m.MinimumSequence = 1
		}
		b, _ := json.Marshal(m)
		file := filepath.Join(cfg, "manifest")
		if os.WriteFile(file, b, 0600) != nil {
			t.Fatal("write fixture")
		}
		dest := filepath.Join(cfg, receipt(i)+".signature")
		args := []string{"sign", p.Fingerprint, hash(b), file, dest}
		if run(args, base, io.Discard, now) != nil {
			t.Fatal("sign CLI", i)
		}
		raw, e := os.ReadFile(dest)
		if e != nil || len(raw) != 64 || bytes.Equal(last, raw) {
			t.Fatal("signature invalid")
		}
		last = raw
		if run(args, base, io.Discard, now) == nil {
			t.Fatal("overwrote output")
		}
		if b, e := os.ReadFile(dest); e != nil || !bytes.Equal(b, last) {
			t.Fatal("changed existing output")
		}
	}
}
