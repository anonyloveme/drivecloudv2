//go:build linux

package forwardhost

// A signed host-only compatibility successor is not a runtime promotion. This
// verifier binds BOTH immutable releases to the protected original stage and
// supplemental installation records, while requiring the original runtime
// identity and identical signed unit bytes. It never installs or executes a
// downloaded file, changes policy, or authorizes a new enrollment itself.

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const compatibilityFile = "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility.json"
const compatArtifactRoot = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.3-host-signed-input"
const previousArtifactRoot = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.2-signed-input"
const priorSupervisorArchive = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.3-host-history/drivecloud-update-supervisor.original-inode"
const priorActivationFile = operator + "/forward-2.0.2-signed-host-history/auth-activation-result.json"
const compatInstallFile = "/etc/drivecloud-bootstrap-operator/forward-2.0.2/signed-host-bundle-receipt.json"
const supervisorFile = "/usr/libexec/drivecloud-update-supervisor"

var memberNames = [...]string{"drivecloud-update-supervisor", "drivecloud-bootstrap-auth.socket", "drivecloud-bootstrap-auth.service", "drivecloud-update-forward.service"}
var memberPaths = [...]string{supervisorFile, "/etc/systemd/system/drivecloud-bootstrap-auth.socket", "/etc/systemd/system/drivecloud-bootstrap-auth.service", "/etc/systemd/system/drivecloud-update.service"}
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
type compatibilityReceipt struct {
	AuthServiceStarted   bool          `json:"auth_service_started"`
	AuthSocket           [4]uint64     `json:"auth_socket"`
	Current              compatRelease `json:"current"`
	Format               int           `json:"format"`
	Installed            [4]compatFile `json:"installed"`
	ManagerReload        bool          `json:"manager_reload"`
	NormalServiceStarted bool          `json:"normal_service_started"`
	NormalSocket         [4]uint64     `json:"normal_socket"`
	Phase                string        `json:"phase"`
	Previous             compatRelease `json:"previous"`
	PriorActivationSHA   string        `json:"prior_activation_receipt_sha256"`
	PriorStageSHA        string        `json:"prior_stage_receipt_sha256"`
	PriorSupervisor      compatFile    `json:"prior_supervisor"`
	Unix                 int64         `json:"unix"`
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
		return nil, a, refusal
	}
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		var s unix.Stat_t
		if unix.Lstat(d, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Uid != 0 || s.Gid != 0 || s.Mode&022 != 0 {
			return nil, a, refusal
		}
		if d == "/" {
			break
		}
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, a, refusal
	}
	f := os.NewFile(uintptr(fd), "compatibility")
	if unix.Fstat(fd, &a) != nil || a.Mode&0177777 != unix.S_IFREG|mode || a.Uid != 0 || a.Gid != 0 || a.Nlink != 1 || a.Size <= 0 || a.Size > max {
		f.Close()
		return nil, a, refusal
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
		return "", refusal
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func matchInstalled(v compatFile, member compatMember, path string, mode uint32) error {
	if v.Path != path || v.Mode != mode || v.Bytes != member.Bytes || v.SHA != member.SHA || v.Uid != 0 || v.Gid != 0 || v.Dev == 0 || v.Ino == 0 {
		return refusal
	}
	f, a, e := openCompat(path, mode, member.Bytes)
	if e != nil {
		return refusal
	}
	defer f.Close()
	h, e := hashReader(f, a.Size)
	if e != nil || h != v.SHA || a.Size != v.Bytes || uint64(a.Dev) != v.Dev || a.Ino != v.Ino || !stableCompat(f, path, a) {
		return refusal
	}
	return nil
}
func signedHostPackage(v compatRelease, root string) error {
	if v.ArtifactBytes <= 0 || v.ArtifactBytes > 256<<20 {
		return refusal
	}
	path := root + "/telecloud"
	f, a, e := openCompat(path, 0400, v.ArtifactBytes)
	if e != nil {
		return refusal
	}
	defer f.Close()
	h, e := hashReader(f, a.Size)
	if e != nil || a.Size != v.ArtifactBytes || h != v.ArtifactSHA || !stableCompat(f, path, a) {
		return refusal
	}
	ef, e := elf.NewFile(f)
	if e != nil {
		return refusal
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Data != elf.ELFDATA2LSB || ef.Machine != elf.EM_AARCH64 || (ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN) {
		return refusal
	}
	var found *elf.Section
	for _, s := range ef.Sections {
		if s.Name == ".drivecloud.host.v1" {
			if found != nil {
				return refusal
			}
			found = s
		}
	}
	if found == nil || found.Type != elf.SHT_PROGBITS || found.Flags != 0 || found.Addr != 0 || found.Addralign != 1 || found.Offset > uint64(a.Size) || found.Size > uint64(a.Size)-found.Offset || found.Size > uint64(96<<20)+3*(64<<10)+8204 || found.Size < 12 {
		return refusal
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP || p.Off > uint64(a.Size) || p.Filesz > uint64(a.Size)-p.Off {
			return refusal
		}
		if p.Filesz > 0 && found.Offset < p.Off+p.Filesz && p.Off < found.Offset+found.Size {
			return refusal
		}
	}
	r := found.Open()
	var hdr [12]byte
	if _, e = io.ReadFull(r, hdr[:]); e != nil || string(hdr[:8]) != "DCHOST01" {
		return refusal
	}
	n := int64(binary.LittleEndian.Uint32(hdr[8:]))
	if n < 1 || n > 8192 || n > int64(found.Size)-12 {
		return refusal
	}
	body := make([]byte, n)
	if _, e = io.ReadFull(r, body); e != nil {
		return refusal
	}
	var m packManifest
	if up.CanonicalDecode(body, &m) != nil || m.Format != 1 || m.Version != v.Version || m.Commit != v.Commit || len(m.Files) != 4 {
		return refusal
	}
	total := 12 + n
	for i, member := range m.Files {
		max := int64(64 << 10)
		if i == 0 {
			max = 96 << 20
		}
		if (compatMember{Bytes: member.Bytes, Name: member.Name, SHA: member.SHA}) != v.Members[i] || member.Name != memberNames[i] || !validSHA(member.SHA) || member.Bytes <= 0 || member.Bytes > max || member.Bytes > int64(found.Size)-total {
			return refusal
		}
		got, e := hashReader(io.LimitReader(r, member.Bytes), member.Bytes)
		if e != nil || got != member.SHA {
			return refusal
		}
		total += member.Bytes
	}
	if total != int64(found.Size) || !stableCompat(f, path, a) {
		return refusal
	}
	return nil
}
func validateCompatRelease(p up.Policy, floor tx.Identity, v compatRelease, root, version string, seq uint64, at time.Time) (tx.Identity, error) {
	var bad tx.Identity
	b, e := exact(root+"/envelope.json", v.EnvelopeSHA, up.MaxEnvelopeBytes)
	if e != nil {
		return bad, refusal
	}
	p.InstalledSequence = floor.Sequence
	p.InstalledVersion = floor.Version
	p.InstalledCommit = floor.Commit
	p.InstalledSchema = floor.Schema
	p.InstalledManifestSHA = floor.ManifestSHA256
	signed, e := up.VerifyEnvelope(b, p, up.Floor{Sequence: floor.Sequence, Version: floor.Version, Hash: floor.ManifestSHA256}, at)
	if e != nil || !signed.Compatible(p) {
		return bad, refusal
	}
	m, a := signed.Manifest(), signed.Artifact()
	id := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: signed.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	tag := "drivecloud-v2-2-2.0.2"
	if seq == 3 {
		tag = "drivecloud-v2-3-2.0.3"
	} else if seq == 4 {
		tag = "drivecloud-v2-4-2.0.4"
	} else if seq == 5 {
		tag = "drivecloud-v2-5-2.0.5"
	} else if seq == 6 {
		tag = "drivecloud-v2-6-2.0.6"
	} else if seq == 7 {
		tag = "drivecloud-v2-7-2.0.7"
	} else if seq != 2 {
		return bad, refusal
	}
	if !id.Valid() || v.Sequence != seq || id.Sequence != seq || v.Version != version || id.Version != version || id.Commit != v.Commit || id.ManifestSHA256 != v.ManifestSHA || id.ArtifactSHA256 != v.ArtifactSHA || id.ArtifactBytes != v.ArtifactBytes || m.ReleaseID != tag || m.MinimumSequence != floor.Sequence || m.FromSchema != floor.Schema || m.ToSchema != floor.Schema || !m.BackwardCompatible || m.MigrationSHA != "" || len(m.Artifacts) != 1 || a.Arch != "arm64" || a.OS != "linux" || id.Commit == floor.Commit || id.ArtifactSHA256 == floor.ArtifactSHA256 {
		return bad, refusal
	}
	if signedHostPackage(v, root) != nil {
		return bad, refusal
	}
	return id, nil
}
func actualSocket(path string, v [4]uint64) bool {
	var s, t unix.Stat_t
	if v[0] == 0 || v[1] == 0 || v[2] == 0 || v[3] == 0 || unix.Lstat(path, &s) != nil || s.Mode&0177777 != unix.S_IFSOCK|0660 || s.Uid != 0 || s.Gid != 65532 || uint64(s.Dev) != v[0] || s.Ino != v[1] {
		return false
	}
	// The listener stays in PID1 even when its short-lived service accepts an
	// authorized local peer. Match only the unique actual LISTEN entry, not
	// accepted connections which legitimately can have the same path.
	f, e := os.Open("/proc/1/net/unix")
	if e != nil {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	ce := f.Close()
	if e != nil || ce != nil || len(raw) > 4<<20 {
		return false
	}
	matches := 0
	for _, l := range strings.Split(string(raw), "\n") {
		x := strings.Fields(l)
		if len(x) == 8 && x[7] == path && x[3] == "00010000" && x[4] == "0001" && x[5] == "01" {
			n, e := strconv.ParseUint(x[6], 10, 64)
			if e != nil || n != v[3] {
				return false
			}
			matches++
		}
	}
	if matches != 1 {
		return false
	}
	fd, e := os.ReadDir("/proc/1/fd")
	if e != nil {
		return false
	}
	want := "socket:[" + strconv.FormatUint(v[3], 10) + "]"
	held := 0
	for _, entry := range fd {
		q := filepath.Join("/proc/1/fd", entry.Name())
		link, e := os.Readlink(q)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return false
		}
		if link != want {
			continue
		}
		var k unix.Stat_t
		if unix.Stat(q, &k) != nil || k.Mode&unix.S_IFMT != unix.S_IFSOCK || uint64(k.Dev) != v[2] || k.Ino != v[3] {
			return false
		}
		if again, e := os.Readlink(q); e != nil || again != want {
			return false
		}
		held++
	}
	return held == 1 && unix.Lstat(path, &t) == nil && s.Dev == t.Dev && s.Ino == t.Ino && s.Ctim == t.Ctim && s.Mode == t.Mode && s.Uid == t.Uid && s.Gid == t.Gid
}

// VerifyHostCompatibility accepts the signed 2.0.3 supervisor ONLY for the
// original not-yet-admitted signed 2.0.2 runtime. The exact one-file host
// supersession receipt is part of the separately confirmed transition proof.
func verifyFirstCompatibility(runtimeID tx.Identity, priorInstallReceiptSHA, compatibilityReceiptSHA string, at time.Time, archivedCurrent bool, historicalAuth *[4]uint64) error {
	if historicalAuth != nil && !archivedCurrent {
		return refusal
	}
	if os.Geteuid() != 0 || !runtimeID.Valid() || runtimeID.Sequence != 2 || runtimeID.Version != "2.0.2" || !validSHA(priorInstallReceiptSHA) || !validSHA(compatibilityReceiptSHA) {
		return refusal
	}
	var r compatibilityReceipt
	b, e := exact(compatibilityFile, compatibilityReceiptSHA, 65536)
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.Format != 1 || r.Phase != "signed_host_compatibility_installed_not_activated" || r.ManagerReload || r.NormalServiceStarted || r.AuthServiceStarted || r.Unix <= 0 || r.Unix > at.Unix() || r.PriorStageSHA != priorInstallReceiptSHA || !validSHA(r.PriorActivationSHA) {
		return refusal
	}
	// These are actual earlier durable receipts; do not alter them or substitute
	// a generic proof from the new supervisor.
	stage, e := exact(compatInstallFile, priorInstallReceiptSHA, 1<<20)
	if e != nil {
		return refusal
	}
	var s struct {
		Installed [4]compatFile `json:"installed"`
		Format    int           `json:"format"`
		Phase     string        `json:"phase"`
		Verified  struct {
			Sequence                                               uint64
			Version, Commit, ManifestSHA, EnvelopeSHA, ArtifactSHA string
			Bytes                                                  int64
		} `json:"verified"`
	}
	if json.Unmarshal(stage, &s) != nil || s.Format != 1 || s.Phase != "signed_host_bundle_installed_not_activated" || s.Verified.Sequence != 2 || s.Verified.Version != "2.0.2" || s.Verified.Commit != r.Previous.Commit || s.Verified.EnvelopeSHA != r.Previous.EnvelopeSHA || s.Verified.ManifestSHA != r.Previous.ManifestSHA || s.Verified.Bytes != r.Previous.ArtifactBytes || s.Verified.ArtifactSHA != r.Previous.ArtifactSHA {
		return refusal
	}
	a, e := exact(priorActivationFile, r.PriorActivationSHA, 65536)
	if e != nil {
		return refusal
	}
	var act struct {
		Format               int       `json:"format"`
		Phase                string    `json:"phase"`
		StageReceipt         string    `json:"stage_receipt"`
		NormalSocket         [4]uint64 `json:"normal_socket"`
		AuthSocket           [4]uint64 `json:"auth_socket"`
		AuthSocketStartCount int       `json:"auth_socket_start_count"`
		ManagerReloadCount   int       `json:"manager_reload_count"`
		AuthServiceStarted   bool      `json:"auth_service_started"`
		NormalServiceStarted bool      `json:"normal_service_started"`
	}
	if json.Unmarshal(a, &act) != nil || act.Format != 1 || act.Phase != "dedicated_auth_socket_active_services_not_started" || act.StageReceipt != priorInstallReceiptSHA || act.NormalSocket != r.NormalSocket || act.AuthSocket != r.AuthSocket || act.AuthSocketStartCount != 1 || act.ManagerReloadCount != 1 || act.AuthServiceStarted || act.NormalServiceStarted {
		return refusal
	}
	if !actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket) || !compatAuthSocket(r.AuthSocket, historicalAuth) {
		return refusal
	}
	raw, e := protected(etc+"/policy.json", 16384)
	if e != nil {
		return refusal
	}
	p, e := up.DecodePolicy(raw)
	if e != nil || !validSHA(p.InstalledManifestSHA) || p.InstalledSequence != 1 || p.InstalledVersion != "2.0.0" {
		return refusal
	}
	prior := tx.Identity{Sequence: p.InstalledSequence, Version: p.InstalledVersion, Commit: p.InstalledCommit, Schema: p.InstalledSchema, ManifestSHA256: p.InstalledManifestSHA}
	// Only the signed A floor components are needed by the release verifier.
	// Obtain A's artifact identity from the exact protected signed A envelope
	// under the stock original acceptance point; never infer it from 2.0.2.
	orig, e := protected(etc+"/bootstrap-a-envelope.json", up.MaxEnvelopeBytes)
	if e != nil {
		return refusal
	}
	var pp struct {
		TimeUnix int64
		Runtime  struct{ Identity tx.Identity }
	}
	prom, e := protected(operator+"/promotion.json", 4<<20)
	if e != nil || json.Unmarshal(prom, &pp) != nil || pp.TimeUnix <= 0 || pp.TimeUnix > at.Unix() || !pp.Runtime.Identity.Valid() || pp.Runtime.Identity.Sequence != prior.Sequence || pp.Runtime.Identity.Commit != prior.Commit || pp.Runtime.Identity.ManifestSHA256 != prior.ManifestSHA256 {
		return refusal
	}
	prior = pp.Runtime.Identity
	if verifyIdentity(orig, p, up.Floor{Sequence: prior.Sequence, Version: prior.Version, Hash: prior.ManifestSHA256}, prior, time.Unix(pp.TimeUnix, 0)) != nil {
		return refusal
	}
	if v, e := validateCompatRelease(p, prior, r.Previous, previousArtifactRoot, "2.0.2", 2, at); e != nil || v != runtimeID {
		return refusal
	}
	if _, e := validateCompatRelease(p, runtimeID, r.Current, compatArtifactRoot, "2.0.3", 3, at); e != nil {
		return refusal
	}
	historical := s.Installed[0]
	if historical.Path != supervisorFile {
		return refusal
	}
	historical.Path = priorSupervisorArchive
	if historical != r.PriorSupervisor {
		return refusal
	}
	for i := 1; i < 4; i++ {
		if s.Installed[i] != r.Installed[i] {
			return refusal
		}
	}
	if r.Previous.Members[0] == r.Current.Members[0] {
		return refusal
	}
	for i := range memberPaths {
		if i > 0 && r.Previous.Members[i] != r.Current.Members[i] {
			return refusal
		}
		observed := r.Installed[i]
		path := memberPaths[i]
		if archivedCurrent && i == 0 {
			path = thirdSupervisorArchive
			observed.Path = path
		}
		if matchInstalled(observed, r.Current.Members[i], path, memberModes[i]) != nil {
			return refusal
		}
	}
	if matchInstalled(r.PriorSupervisor, r.Previous.Members[0], priorSupervisorArchive, 0500) != nil || r.PriorSupervisor.Dev == r.Installed[0].Dev && r.PriorSupervisor.Ino == r.Installed[0].Ino {
		return refusal
	}
	// Recheck the exact supplemental receipt after the two complete signed ELF
	// scans and live host-inode checks. The preexisting original proof stays put.
	z, e := exact(compatibilityFile, compatibilityReceiptSHA, 65536)
	if e != nil || !bytes.Equal(z, b) || !actualSocket("/run/drivecloud-updater/control.sock", r.NormalSocket) || !compatAuthSocket(r.AuthSocket, historicalAuth) {
		return refusal
	}
	return nil
}
