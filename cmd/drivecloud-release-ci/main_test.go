package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"telecloud/updater"
	"testing"
	"time"
)

func write(t *testing.T, p string, b []byte) {
	t.Helper()
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func sample(n uint64, now time.Time) updater.Manifest {
	return updater.Manifest{Product: "drivecloud-v2", Repository: repo, Channel: "stable", Sequence: n, ReleaseID: fmt.Sprintf("drivecloud-v2-%d-2.0.%d", n, n-1), Version: fmt.Sprintf("2.0.%d", n-1), Commit: strings.Repeat(fmt.Sprint(n), 40), IssuedUnix: now.Add(-time.Minute).Unix(), ExpiresUnix: now.Add(time.Hour).Unix(), MinimumSequence: 1, FromSchema: 1, ToSchema: 1, BackwardCompatible: true, Artifacts: []updater.Artifact{{OS: "linux", Arch: "arm64", Name: assetName, Bytes: 128, SHA256: strings.Repeat("b", 64)}}, Notes: []string{"Synthetic test only"}}
}
func setup(t *testing.T) (string, []byte, []byte, time.Time) {
	t.Helper()
	d := t.TempDir()
	for _, x := range []string{"reservations", "receipts"} {
		if e := os.Mkdir(filepath.Join(d, x), 0700); e != nil {
			t.Fatal(e)
		}
		write(t, filepath.Join(d, x, ".keep"), []byte("release-control\n"))
	}
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { clear(key) })
	return d, pub, key, time.Now().UTC()
}
func reserve(t *testing.T, d string, m updater.Manifest, prev string) []byte {
	t.Helper()
	r := proposal{1, 42, 43, strings.Repeat("d", 40), strings.Repeat("a", 64), strings.Repeat("c", 64), prev, base64.StdEncoding.EncodeToString(marshal(t, m))}
	b := marshal(t, r)
	write(t, filepath.Join(d, "reservations", filename(int(m.Sequence))), b)
	return b
}
func TestExactGenesisAndNextReceipt(t *testing.T) {
	d, pub, key, now := setup(t)
	b64 := base64.StdEncoding.EncodeToString(pub)
	fp := digest(pub)
	aRaw := reserve(t, d, sample(1, now), "")
	a, e := inspect(d, digest(aRaw), "genesis", b64, fp, false, now)
	if e != nil {
		t.Fatal(e)
	}
	ae, e := signExact(a, key[:32], now)
	if e != nil {
		t.Fatal(e)
	}
	ae2, e := signExact(a, key[:32], now)
	if e != nil || string(ae) != string(ae2) {
		t.Fatal("same approval not deterministic")
	}
	if _, e = signExact(a, make([]byte, 32), now); e == nil {
		t.Fatal("wrong key")
	}
	write(t, filepath.Join(d, "receipts", filename(1)), ae)
	if _, e = inspect(d, digest(aRaw), "genesis", b64, fp, false, now); e == nil {
		t.Fatal("resigned finalized release")
	}
	if _, e = inspect(d, digest(aRaw), "genesis", b64, fp, true, now); e != nil {
		t.Fatal(e)
	}
	bRaw := reserve(t, d, sample(2, now), digest(ae))
	b, e := inspect(d, digest(bRaw), digest(ae), b64, fp, false, now)
	if e != nil {
		t.Fatal(e)
	}
	be, e := signExact(b, key[:32], now)
	if e != nil {
		t.Fatal(e)
	}
	write(t, filepath.Join(d, "receipts", filename(2)), be)
	checked, e := inspect(d, digest(bRaw), digest(ae), b64, fp, true, now)
	if e != nil || checked.EnvelopeSHA256 != digest(be) || checked.ManifestSHA256 != b.ManifestSHA256 {
		t.Fatal("final exact receipt", e)
	}
}
func TestFailClosedHistoryAndCanonicalProposal(t *testing.T) {
	d, pub, key, now := setup(t)
	b64 := base64.StdEncoding.EncodeToString(pub)
	fp := digest(pub)
	aRaw := reserve(t, d, sample(1, now), "")
	a, e := inspect(d, digest(aRaw), "genesis", b64, fp, false, now)
	if e != nil {
		t.Fatal(e)
	}
	ae, e := signExact(a, key[:32], now)
	if e != nil {
		t.Fatal(e)
	}
	write(t, filepath.Join(d, "receipts", filename(1)), ae)
	br := reserve(t, d, sample(2, now), digest(ae))
	for _, tt := range []struct {
		name, pin, fp, approval string
		when                    time.Time
	}{
		{"wrong predecessor", "genesis", fp, digest(br), now}, {"wrong key pin", digest(ae), strings.Repeat("d", 64), digest(br), now}, {"changed approval", digest(ae), fp, strings.Repeat("e", 64), now}, {"expired", digest(ae), fp, digest(br), now.Add(2 * time.Hour)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, e := inspect(d, tt.approval, tt.pin, b64, tt.fp, false, tt.when); e == nil {
				t.Fatal("accepted bad input")
			}
		})
	}
	write(t, filepath.Join(d, "receipts", filename(1)), []byte("{}"))
	if _, e = inspect(d, digest(br), digest(ae), b64, fp, false, now); e == nil {
		t.Fatal("accepted replaced receipt")
	}
	write(t, filepath.Join(d, "receipts", filename(1)), ae)
	p := filepath.Join(d, "reservations", filename(2))
	bad := append(append([]byte{}, br...), '\n')
	write(t, p, bad)
	if _, e = inspect(d, digest(bad), digest(ae), b64, fp, false, now); e == nil {
		t.Fatal("accepted noncanonical")
	}
	write(t, p, br)
	write(t, filepath.Join(d, "reservations", filename(4)), br)
	if _, e = inspect(d, digest(br), digest(ae), b64, fp, false, now); e == nil {
		t.Fatal("accepted sequence gap")
	}
}
func TestRejectWrongScopeAndRollback(t *testing.T) {
	d, pub, _, now := setup(t)
	b64 := base64.StdEncoding.EncodeToString(pub)
	fp := digest(pub)
	tests := []struct {
		name   string
		change func(*updater.Manifest)
	}{
		{"repo", func(m *updater.Manifest) { m.Repository = "drivecloud-qa/isolated-fixture" }},
		{"channel", func(m *updater.Manifest) { m.Channel = "beta" }},
		{"schema", func(m *updater.Manifest) { m.ToSchema = 2 }},
		{"wrong genesis", func(m *updater.Manifest) { m.Version = "2.0.1"; m.ReleaseID = "drivecloud-v2-1-2.0.1" }},
		{"arch", func(m *updater.Manifest) { m.Artifacts[0].Arch = "amd64" }},
		{"bad artifact name", func(m *updater.Manifest) { m.Artifacts[0].Name = "x" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := sample(1, now)
			tt.change(&m)
			a := reserve(t, d, m, "")
			if _, e := inspect(d, digest(a), "genesis", b64, fp, false, now); e == nil {
				t.Fatal("accepted wrong scope")
			}
		})
	}
}
func TestExactAsset(t *testing.T) {
	// Native tiny ARM64 static artifacts, if supplied explicitly, to prove strict
	// scope and the absence of build tags. These aren't production app binaries.
	stock, qa := os.Getenv("DC_RELEASE_CI_STOCK_FIXTURE"), os.Getenv("DC_RELEASE_CI_TAGGED_FIXTURE")
	if stock == "" || qa == "" {
		t.Skip("explicit disposable ELF fixtures required")
	}
	for _, x := range []struct {
		file   string
		should bool
	}{{stock, true}, {qa, false}} {
		b, e := os.ReadFile(x.file)
		if e != nil {
			t.Fatal(e)
		}
		a := updater.Artifact{OS: "linux", Arch: "arm64", Name: assetName, Bytes: int64(len(b)), SHA256: digest(b)}
		e = checkAsset(x.file, a)
		if (e == nil) != x.should {
			t.Fatal("asset disposition", x.should, e)
		}
		a.SHA256 = strings.Repeat("f", 64)
		if checkAsset(x.file, a) == nil {
			t.Fatal("hash mismatch accepted")
		}
	}
}
