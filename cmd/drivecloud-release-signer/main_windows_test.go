//go:build windows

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
	"os/exec"
	"path/filepath"
	"strings"
	"telecloud/updater"
	"testing"
	"time"
)

func testManifest(s uint64, now time.Time) updater.Manifest {
	return updater.Manifest{Product: updater.Product, Repository: repo, Channel: "stable", Sequence: s, ReleaseID: fmt.Sprintf("drivecloud-v2-%d-2.0.%d", s, s-1), Version: fmt.Sprintf("2.0.%d", s-1), Commit: strings.Repeat(fmt.Sprint(s), 40), IssuedUnix: now.Unix(), ExpiresUnix: now.Add(4 * time.Hour).Unix(), MinimumSequence: 1, FromSchema: 2, ToSchema: 2, BackwardCompatible: true, Artifacts: []updater.Artifact{{OS: "linux", Arch: "arm64", Name: "drivecloud-v2-linux-arm64", Bytes: 1024, SHA256: strings.Repeat("d", 64)}}, Notes: []string{"Synthetic fixture only"}}
}
func TestSyntheticWindowsSigningAndConsumer(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	var output bytes.Buffer
	var pub proof
	if e := run([]string{"enroll-new-key"}, base, &output, now); e != nil {
		t.Fatalf("fixture enroll: %v", e)
	}
	if e := json.Unmarshal(output.Bytes(), &pub); e != nil {
		t.Fatal(e)
	}
	if run([]string{"enroll-new-key"}, base, io.Discard, now) == nil {
		t.Fatal("replaced root")
	}
	v, e := openVault(base, false)
	if e != nil {
		t.Fatal(e)
	}
	defer v.close()
	if v2, e := openVault(base, false); e == nil {
		v2.close()
		t.Fatal("double lock")
	}
	k, e := v.key()
	if e != nil {
		t.Fatal(e)
	}
	defer clear(k)
	box, e := v.get(keyName, 16384)
	if e != nil || len(box) <= ed25519.SeedSize || bytes.Contains(box, k[:32]) {
		t.Fatal("seed not private")
	}
	m := testManifest(1, now)
	a, _ := json.Marshal(m)
	sig, e := v.sign(a, pub.Fingerprint, hash(a), now)
	if e != nil {
		t.Fatal("genesis sign", e)
	}
	key, _ := base64.StdEncoding.DecodeString(pub.PublicKey)
	if !ed25519.Verify(key, updater.SigningMessage(a), sig) || ed25519.Verify(key, a, sig) {
		t.Fatal("domain separation")
	}
	sig2, e := v.sign(a, pub.Fingerprint, hash(a), now)
	if e != nil || !bytes.Equal(sig, sig2) {
		t.Fatal("not idempotent")
	}
	reject := func(b []byte, fp, d string, tm time.Time) {
		t.Helper()
		if _, e := v.sign(b, fp, d, tm); e == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
	reject(a, strings.Repeat("0", 64), hash(a), now)
	reject(a, pub.Fingerprint, strings.Repeat("0", 64), now)
	reject(a, pub.Fingerprint, hash(a), now.Add(5*time.Hour))
	other := m
	other.Notes = []string{"same seq replacement"}
	ob, _ := json.Marshal(other)
	reject(ob, pub.Fingerprint, hash(ob), now)
	for _, mut := range []func(*updater.Manifest){func(m *updater.Manifest) { m.Repository = "other/repo" }, func(m *updater.Manifest) { m.Channel = "beta" }, func(m *updater.Manifest) { m.Sequence = 3 }, func(m *updater.Manifest) { m.Version = "2.0.0" }, func(m *updater.Manifest) { m.FromSchema = 4; m.ToSchema = 4 }, func(m *updater.Manifest) { m.MinimumSequence = 2 }} {
		m := testManifest(2, now)
		mut(&m)
		b, _ := json.Marshal(m)
		reject(b, pub.Fingerprint, hash(b), now)
	}
	b, _ := json.Marshal(testManifest(2, now))
	sig, e = v.sign(b, pub.Fingerprint, hash(b), now)
	if e != nil {
		t.Fatal("B sign", e)
	}
	env, e := v.get(receipt(2), updater.MaxEnvelopeBytes)
	if e != nil {
		t.Fatal(e)
	}
	p := updater.Policy{Repository: repo, Channel: "stable", PublicKey: pub.PublicKey, InstalledSequence: 1, InstalledManifestSHA: fmt.Sprintf("%x", sha256.Sum256(a)), InstalledVersion: "2.0.0", InstalledCommit: m.Commit, InstalledSchema: 2, Architecture: "arm64", UIOrigin: "https://fixture.invalid", StateDir: filepath.Join(base, "runtime")}
	ver, e := updater.VerifyEnvelope(env, p, updater.Floor{Sequence: 1, Hash: p.InstalledManifestSHA, Version: p.InstalledVersion}, now)
	if e != nil || ver.Manifest().Version != "2.0.1" || !ver.Compatible(p) {
		t.Fatal("consumer", e)
	}
	oldEnv, _ := v.get(receipt(1), updater.MaxEnvelopeBytes)
	if _, e = updater.VerifyEnvelope(oldEnv, p, updater.Floor{Sequence: 2, Version: "2.0.1", Hash: hash(b)}, now); e == nil {
		t.Fatal("consumer rollback")
	}
	reject(a, pub.Fingerprint, hash(a), now)
	if _, e = safePublicPath(filepath.Join(base, namespace, keyName), v.path); e == nil {
		t.Fatal("vault as output")
	}
}
func TestRefuseHardlinkAndAcl(t *testing.T) {
	base := t.TempDir()
	v, e := openVault(base, true)
	if e != nil {
		t.Fatal("fixture vault", e)
	}
	if e = v.enroll(); e != nil {
		t.Fatal(e)
	}
	v.close()
	key := filepath.Join(base, namespace, keyName)
	if e = os.Link(key, filepath.Join(base, "link.dpapi")); e != nil {
		t.Fatal(e)
	}
	v, e = openVault(base, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.key(); e == nil {
		t.Fatal("accepted hardlink")
	}
	v.close()
	p := filepath.Join(base, namespace)
	sd, e := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if e != nil {
		t.Fatal(e)
	}
	acl, _, e := sd.DACL()
	if e != nil {
		t.Fatal(e)
	}
	if e = windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); e != nil {
		t.Fatal(e)
	}
	if v, e = openVault(base, false); e == nil {
		v.close()
		t.Fatal("loose ACL accepted")
	}
}
func TestRejectReparseAncestor(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "real")
	if e := os.Mkdir(real, 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(d, "link")
	if e := os.Symlink(real, link); e != nil {
		c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:DC_QA_LINK -Target $env:DC_QA_REAL -ErrorAction Stop | Out-Null")
		c.Env = append(os.Environ(), "DC_QA_LINK="+link, "DC_QA_REAL="+real)
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("fixture junction: %v %s", e, b)
		}
	}
	if v, e := openVault(link, true); e == nil {
		v.close()
		t.Fatal("accepted reparse ancestor")
	}
}

func TestVaultMediaPreflight(t *testing.T) {
	const flags = windows.FILE_PERSISTENT_ACLS | windows.FILE_SUPPORTS_HARD_LINKS | windows.FILE_SUPPORTS_REPARSE_POINTS
	const direct = `\Device\HarddiskVolume3`
	for _, tc := range []struct {
		name       string
		disk       uint32
		device, fs string
		flags      uint32
		want       bool
	}{
		{"fixed NTFS", windows.DRIVE_FIXED, direct, "NTFS", flags, true},
		{"remote NTFS mapping", windows.DRIVE_REMOTE, direct, "NTFS", flags, false},
		{"redirector masquerading as fixed", windows.DRIVE_FIXED, `\Device\LanmanRedirector\server\share`, "NTFS", flags, false},
		{"SUBST", windows.DRIVE_FIXED, `\??\C:\test`, "NTFS", flags, false},
		{"volume subdirectory", windows.DRIVE_FIXED, direct + `\directory`, "NTFS", flags, false},
		{"removable NTFS", windows.DRIVE_REMOVABLE, direct, "NTFS", flags, false},
		{"FAT32", windows.DRIVE_FIXED, direct, "FAT32", flags, false},
		{"ReFS", windows.DRIVE_FIXED, direct, "ReFS", flags, false},
		{"missing ACL support", windows.DRIVE_FIXED, direct, "NTFS", flags &^ windows.FILE_PERSISTENT_ACLS, false},
		{"read only", windows.DRIVE_FIXED, direct, "NTFS", flags | windows.FILE_READ_ONLY_VOLUME, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fixedNTFSMedia(tc.disk, tc.device, tc.fs, tc.flags); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
	// The actual Windows test machine must also pass the API-backed check of
	// its disposable directory, not just the synthetic media classification.
	base := t.TempDir()
	dev, driveType, e := vaultDrive(base)
	if e != nil {
		t.Fatal("fixture drive preflight", e)
	}
	h, e := dirhandle(filepath.VolumeName(base)+`\`, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(h)
	if e = checkVaultRoot(h, dev, driveType); e != nil {
		t.Fatal("fixture root media", e)
	}
	if e = checkVaultRoot(h, dev+`\wrong`, driveType); e == nil {
		t.Fatal("accepted mismatching root identity")
	}
	if _, _, e := vaultDrive(`\\example.invalid\share\profile`); e == nil {
		t.Fatal("accepted UNC path")
	}
}
