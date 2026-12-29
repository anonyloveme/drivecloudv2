//go:build linux

package lifecycle

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	up "telecloud/updater"
	"telecloud/updater/startup"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	firstBExtensionPath          = etc + "/first-b-capability-extension.json"
	firstBHostReceipt            = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-first-b-host-compatibility-v1.json"
	firstBPriorHostReceipt       = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v5.json"
	firstBHostArtifactRoot       = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.8-host-signed-input"
	firstBPriorHostArtifactRoot  = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.7-host-signed-input"
	firstBPriorSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.8-host-history/drivecloud-update-supervisor.original-inode"
)

type firstBCapabilityExtension struct {
	Format                                                                                                                            int
	Purpose                                                                                                                           string
	Base, FirstB                                                                                                                      tx.Identity
	ForwardRecordSHA, ForwardOpenSHA, HostProfileSHA, GenesisRuntimeSHA, PrecedingHostSHA, HostInstallSHA, TemplateSHA, CapabilitySHA string
	ObservedUnix                                                                                                                      int64
}

func validFirstBExtension(x firstBCapabilityExtension) bool {
	if x.Format != 1 || x.Purpose != "signed_first_b_backup_capability_v1" || !x.Base.Valid() || x.Base.Sequence != 2 || x.Base.Version != "2.0.2" || !x.FirstB.Valid() || x.FirstB.Sequence != 8 || x.FirstB.Version != "2.0.8" || x.Base.Schema != x.FirstB.Schema || x.Base.Commit == x.FirstB.Commit || x.Base.ArtifactSHA256 == x.FirstB.ArtifactSHA256 || x.ObservedUnix <= 0 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range []string{x.ForwardRecordSHA, x.ForwardOpenSHA, x.HostProfileSHA, x.GenesisRuntimeSHA, x.PrecedingHostSHA, x.HostInstallSHA, x.TemplateSHA, x.CapabilitySHA} {
		if !validSHA(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}
func validSHA(s string) bool       { return hexN(s, 64) }
func digestFirstB(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func readFirstBRoot(path, want string, max int64) ([]byte, error) {
	if !validSHA(want) {
		return nil, errProof
	}
	b, e := readFirstBProtected(path, max)
	if e != nil || digestFirstB(b) != want {
		return nil, errProof
	}
	return b, nil
}
func readFirstBProtected(path string, max int64) ([]byte, error) {
	f, a, e := openCompat(path, 0400, max)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(b)) != a.Size || !stableCompat(f, path, a) {
		return nil, errProof
	}
	return b, nil
}
func compatIdentity(v compatRelease, schema uint64) tx.Identity {
	return tx.Identity{Sequence: v.Sequence, Version: v.Version, Commit: v.Commit, Schema: schema, ManifestSHA256: v.ManifestSHA, ArtifactSHA256: v.ArtifactSHA, ArtifactBytes: v.ArtifactBytes}
}
func firstBVerifyPackage(pol up.Policy, floor tx.Identity, v compatRelease, root string, now time.Time) (up.Verified, error) {
	var bad up.Verified
	raw, e := readFirstBRoot(root+"/envelope.json", v.EnvelopeSHA, up.MaxEnvelopeBytes)
	if e != nil {
		return bad, e
	}
	target := compatIdentity(v, floor.Schema)
	q, e := verifiedTarget(pol, floor, target, raw, now)
	if e != nil {
		return bad, e
	}
	m := q.Manifest()
	if m.ReleaseID != fmt.Sprintf("drivecloud-v2-%d-%s", target.Sequence, target.Version) || m.MinimumSequence != floor.Sequence || m.FromSchema != floor.Schema || m.ToSchema != floor.Schema || m.MigrationSHA != "" || !m.BackwardCompatible || len(m.Artifacts) != 1 || q.Artifact().OS != "linux" || q.Artifact().Arch != "arm64" || signedHostPackage(v, root) != nil {
		return bad, errProof
	}
	return q, nil
}
func matchFirstBHostExtension(x firstBCapabilityExtension, pol up.Policy) (up.Verified, error) {
	var bad up.Verified
	b, e := readFirstBRoot(firstBPriorHostReceipt, x.PrecedingHostSHA, 65536)
	if e != nil {
		return bad, e
	}
	var old compatibilityReceiptV2
	if up.CanonicalDecode(b, &old) != nil || old.Format != 1 || old.Phase != "signed_host_compatibility_v5_installed_not_activated" || old.ManagerReload || old.NormalServiceStarted || old.AuthServiceStarted || old.Unix <= 0 || old.Unix > x.ObservedUnix || old.Previous.Sequence != 6 || old.Previous.Version != "2.0.6" || old.Current.Sequence != 7 || old.Current.Version != "2.0.7" || !validSHA(old.PriorStageSHA) || !validSHA(old.PriorActivationSHA) || !validSHA(old.PrecedingCompatibilitySHA) {
		return bad, errProof
	}
	raw, e := readFirstBRoot(firstBHostReceipt, x.HostInstallSHA, 65536)
	if e != nil {
		return bad, e
	}
	var n compatibilityReceiptV2
	if up.CanonicalDecode(raw, &n) != nil || n.Format != 1 || n.Phase != "signed_first_b_host_compatibility_installed_not_activated" || n.ManagerReload || n.NormalServiceStarted || n.AuthServiceStarted || n.Unix < old.Unix || n.Unix > x.ObservedUnix || n.PrecedingCompatibilitySHA != x.PrecedingHostSHA || n.Previous != old.Current || n.PriorStageSHA != old.PriorStageSHA || n.PriorActivationSHA != old.PriorActivationSHA || n.AuthSocket != old.AuthSocket || n.NormalSocket != old.NormalSocket || compatIdentity(n.Current, x.Base.Schema) != x.FirstB {
		return bad, errProof
	}
	prev := compatIdentity(old.Previous, x.Base.Schema)
	if !prev.Valid() {
		return bad, errProof
	}
	at := time.Unix(x.ObservedUnix, 0)
	if _, e = firstBVerifyPackage(pol, prev, old.Current, firstBPriorHostArtifactRoot, at); e != nil {
		return bad, e
	}
	q, e := firstBVerifyPackage(pol, x.Base, n.Current, firstBHostArtifactRoot, at)
	if e != nil {
		return bad, e
	}
	archive := old.Installed[0]
	archive.Path = firstBPriorSupervisorArchive
	if n.PriorSupervisor != archive || matchInstalled(archive, old.Current.Members[0], firstBPriorSupervisorArchive, 0500) != nil || n.Current.Members[0] == old.Current.Members[0] || n.Installed[0].Dev == archive.Dev && n.Installed[0].Ino == archive.Ino {
		return bad, errProof
	}
	for i, path := range memberPaths {
		if i > 0 && (n.Current.Members[i] != old.Current.Members[i] || n.Installed[i] != old.Installed[i]) {
			return bad, errProof
		}
		if matchInstalled(n.Installed[i], n.Current.Members[i], path, memberModes[i]) != nil {
			return bad, errProof
		}
	}
	if latest, e := readFirstBRoot(firstBHostReceipt, x.HostInstallSHA, 65536); e != nil || !bytes.Equal(latest, raw) {
		return bad, errProof
	}
	return q, nil
}

// Resolve an immutable root extension without rewriting the original actor profile
// or granting a new session. The target must be a signed exact first-B candidate.
func firstBExtension(p Profile) (firstBCapabilityExtension, approvedCapability, bool, error) {
	var x firstBCapabilityExtension
	var a approvedCapability
	if _, e := os.Lstat(firstBExtensionPath); os.IsNotExist(e) {
		return x, a, false, nil
	} else if e != nil {
		return x, a, false, errProof
	}
	raw, e := readFirstBProtected(firstBExtensionPath, 65536)
	if e != nil || up.CanonicalDecode(raw, &x) != nil || !validFirstBExtension(x) || x.ObservedUnix > time.Now().Unix() || p.BackupTemplateSHA != "" || !p.unchanged() {
		return x, a, true, errProof
	}
	anchor, recordSHA, openSHA, e := startup.ForwardCapabilityAnchor(x.PrecedingHostSHA, x.ObservedUnix)
	if e != nil || anchor.Target != x.Base || recordSHA != x.ForwardRecordSHA || openSHA != x.ForwardOpenSHA || anchor.HostProfileSHA != x.HostProfileSHA || anchor.GenesisRuntimeSHA != x.GenesisRuntimeSHA || x.ObservedUnix < anchor.ObservedUnix {
		return x, a, true, errProof
	}
	capRaw, e := readFirstBRoot(etc+"/backup-capability.json", x.CapabilitySHA, 65536)
	if e != nil || digestFirstB(capRaw) != x.CapabilitySHA || !fixed(capRaw, &a) || a.Format != 1 || a.FirstB != x.FirstB || !hexN(a.PoolID, 32) || !validSHA(a.PoolSHA) || !validSHA(a.ScopeSealSHA) || !validSHA(a.PrivilegesSHA) || !validSHA(a.BackupABISHA) || !validSHA(a.ProvisionSHA) {
		return x, a, true, errProof
	}
	tpl, e := readFirstBRoot(etc+"/backup-template.json", x.TemplateSHA, 512<<10)
	if e != nil || digestFirstB(tpl) != x.TemplateSHA {
		return x, a, true, errProof
	}
	pol, e := up.LoadTrustedPolicy(etc + "/policy.json")
	if e != nil || a.Repository != pol.Repository || a.Channel != pol.Channel || a.SignerSHA != trustKey(pol.PublicKey) {
		return x, a, true, errProof
	}
	v, e := matchFirstBHostExtension(x, pol)
	if e != nil {
		return x, a, true, e
	}
	priv, abi, ok := profileClaim(v.Manifest().Notes)
	if !ok || priv != a.PrivilegesSHA || abi != a.BackupABISHA {
		return x, a, true, errProof
	}
	again, e := readFirstBProtected(firstBExtensionPath, 65536)
	if e != nil || !bytes.Equal(again, raw) {
		return x, a, true, errProof
	}
	return x, a, true, nil
}
func capabilityFor(p Profile, base tx.Identity) (approvedCapability, bool, error) {
	x, a, enabled, e := firstBExtension(p)
	if e != nil {
		return approvedCapability{}, false, e
	}
	if enabled {
		if x.Base != base {
			return approvedCapability{}, false, errProof
		}
		return a, true, nil
	}
	if decoded(etc+"/backup-capability.json", &a) != nil {
		return approvedCapability{}, false, errProof
	}
	return a, false, nil
}

var memberNames = [...]string{"drivecloud-update-supervisor", "drivecloud-bootstrap-auth.socket", "drivecloud-bootstrap-auth.service", "drivecloud-update-forward.service"}
var memberPaths = [...]string{"/usr/libexec/drivecloud-update-supervisor", "/etc/systemd/system/drivecloud-bootstrap-auth.socket", "/etc/systemd/system/drivecloud-bootstrap-auth.service", "/etc/systemd/system/drivecloud-update.service"}
var memberModes = [...]uint32{0500, 0644, 0644, 0644}

type compatMember struct {
	Bytes int64  `json:"bytes"`
	Name  string `json:"name"`
	SHA   string `json:"sha256"`
}
type compatRelease struct {
	ArtifactBytes int64           `json:"artifact_bytes"`
	ArtifactSHA   string          `json:"artifact_sha256"`
	Commit        string          `json:"commit"`
	EnvelopeSHA   string          `json:"envelope_sha256"`
	ManifestSHA   string          `json:"manifest_sha256"`
	Members       [4]compatMember `json:"members"`
	Sequence      uint64          `json:"sequence"`
	Version       string          `json:"version"`
}
type compatFile struct {
	Bytes int64  `json:"bytes"`
	Dev   uint64 `json:"dev"`
	Gid   uint32 `json:"gid"`
	Ino   uint64 `json:"ino"`
	Mode  uint32 `json:"mode"`
	Path  string `json:"path"`
	SHA   string `json:"sha256"`
	Uid   uint32 `json:"uid"`
}
type compatibilityReceiptV2 struct {
	AuthServiceStarted        bool          `json:"auth_service_started"`
	AuthSocket                [4]uint64     `json:"auth_socket"`
	Current                   compatRelease `json:"current"`
	Format                    int           `json:"format"`
	Installed                 [4]compatFile `json:"installed"`
	ManagerReload             bool          `json:"manager_reload"`
	NormalServiceStarted      bool          `json:"normal_service_started"`
	NormalSocket              [4]uint64     `json:"normal_socket"`
	Phase                     string        `json:"phase"`
	PrecedingCompatibilitySHA string        `json:"preceding_compatibility_sha256"`
	Previous                  compatRelease `json:"previous"`
	PriorActivationSHA        string        `json:"prior_activation_receipt_sha256"`
	PriorStageSHA             string        `json:"prior_stage_receipt_sha256"`
	PriorSupervisor           compatFile    `json:"prior_supervisor"`
	Unix                      int64         `json:"unix"`
}

type packManifest struct {
	Format  int    `json:"format"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Files   []struct {
		Name  string `json:"name"`
		Bytes int64  `json:"bytes"`
		SHA   string `json:"sha256"`
	} `json:"files"`
}

func openCompat(path string, mode uint32, max int64) (*os.File, unix.Stat_t, error) {
	var a unix.Stat_t
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || max <= 0 {
		return nil, a, errProof
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		var s unix.Stat_t
		if unix.Lstat(d, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Uid != 0 || s.Gid != 0 || s.Mode&022 != 0 {
			return nil, a, errProof
		}
		if d == "/" {
			break
		}
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, a, errProof
	}
	f := os.NewFile(uintptr(fd), "compatibility")
	if unix.Fstat(fd, &a) != nil || a.Mode&0177777 != unix.S_IFREG|mode || a.Uid != 0 || a.Gid != 0 || a.Nlink != 1 || a.Size <= 0 || a.Size > max {
		f.Close()
		return nil, a, errProof
	}
	return f, a, nil
}
func stableCompat(f *os.File, path string, a unix.Stat_t) bool {
	var b, c unix.Stat_t
	return unix.Fstat(int(f.Fd()), &b) == nil && unix.Lstat(path, &c) == nil && a.Dev == b.Dev && a.Dev == c.Dev && a.Ino == b.Ino && a.Ino == c.Ino && a.Mode == b.Mode && a.Mode == c.Mode && a.Uid == b.Uid && a.Uid == c.Uid && a.Gid == b.Gid && a.Gid == c.Gid && a.Nlink == b.Nlink && a.Nlink == c.Nlink && a.Size == b.Size && a.Size == c.Size && a.Ctim == b.Ctim && a.Ctim == c.Ctim && a.Mtim == b.Mtim && a.Mtim == c.Mtim
}
func hashReader(r io.Reader, n int64) (string, error) {
	h := sha256.New()
	got, e := io.Copy(h, io.LimitReader(r, n+1))
	if e != nil || got != n {
		return "", errProof
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func matchInstalled(v compatFile, member compatMember, path string, mode uint32) error {
	if v.Path != path || v.Mode != mode || v.Bytes != member.Bytes || v.SHA != member.SHA || v.Uid != 0 || v.Gid != 0 || v.Dev == 0 || v.Ino == 0 {
		return errProof
	}
	f, a, e := openCompat(path, mode, member.Bytes)
	if e != nil {
		return errProof
	}
	defer f.Close()
	h, e := hashReader(f, a.Size)
	if e != nil || h != v.SHA || a.Size != v.Bytes || uint64(a.Dev) != v.Dev || a.Ino != v.Ino || !stableCompat(f, path, a) {
		return errProof
	}
	return nil
}
func signedHostPackage(v compatRelease, root string) error {
	if v.ArtifactBytes <= 0 || v.ArtifactBytes > 256<<20 {
		return errProof
	}
	path := root + "/telecloud"
	f, a, e := openCompat(path, 0400, v.ArtifactBytes)
	if e != nil {
		return errProof
	}
	defer f.Close()
	h, e := hashReader(f, a.Size)
	if e != nil || a.Size != v.ArtifactBytes || h != v.ArtifactSHA || !stableCompat(f, path, a) {
		return errProof
	}
	ef, e := elf.NewFile(f)
	if e != nil {
		return errProof
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Data != elf.ELFDATA2LSB || ef.Machine != elf.EM_AARCH64 || (ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN) {
		return errProof
	}
	var found *elf.Section
	for _, s := range ef.Sections {
		if s.Name == ".drivecloud.host.v1" {
			if found != nil {
				return errProof
			}
			found = s
		}
	}
	if found == nil || found.Type != elf.SHT_PROGBITS || found.Flags != 0 || found.Addr != 0 || found.Addralign != 1 || found.Offset > uint64(a.Size) || found.Size > uint64(a.Size)-found.Offset || found.Size > uint64(96<<20)+3*(64<<10)+8204 || found.Size < 12 {
		return errProof
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP || p.Off > uint64(a.Size) || p.Filesz > uint64(a.Size)-p.Off {
			return errProof
		}
		if p.Filesz > 0 && found.Offset < p.Off+p.Filesz && p.Off < found.Offset+found.Size {
			return errProof
		}
	}
	r := found.Open()
	var hdr [12]byte
	if _, e = io.ReadFull(r, hdr[:]); e != nil || string(hdr[:8]) != "DCHOST01" {
		return errProof
	}
	n := int64(binary.LittleEndian.Uint32(hdr[8:]))
	if n < 1 || n > 8192 || n > int64(found.Size)-12 {
		return errProof
	}
	body := make([]byte, n)
	if _, e = io.ReadFull(r, body); e != nil {
		return errProof
	}
	var m packManifest
	if up.CanonicalDecode(body, &m) != nil || m.Format != 1 || m.Version != v.Version || m.Commit != v.Commit || len(m.Files) != 4 {
		return errProof
	}
	total := 12 + n
	for i, member := range m.Files {
		max := int64(64 << 10)
		if i == 0 {
			max = 96 << 20
		}
		if (compatMember{Bytes: member.Bytes, Name: member.Name, SHA: member.SHA}) != v.Members[i] || member.Name != memberNames[i] || !validSHA(member.SHA) || member.Bytes <= 0 || member.Bytes > max || member.Bytes > int64(found.Size)-total {
			return errProof
		}
		got, e := hashReader(io.LimitReader(r, member.Bytes), member.Bytes)
		if e != nil || got != member.SHA {
			return errProof
		}
		total += member.Bytes
	}
	if total != int64(found.Size) || !stableCompat(f, path, a) {
		return errProof
	}
	return nil
}
