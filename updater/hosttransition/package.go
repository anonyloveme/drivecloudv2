package hosttransition

// Non-executing, pure in-memory parser, derived from exact current stock
// cmd/drivecloud-hostpack/main.go and lifecycle signedHostPackage. Stage A
// intentionally does not alter stock pack/extract. Before integration the
// independent diff must factor/share this parser or prove exact equivalence.
import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"io"

	up "telecloud/updater"
)

const (
	sectionName = ".drivecloud.host.v1"
	packMagic   = "DCHOST01"
	maxOuter    = 256 << 20
	maxHost     = 96 << 20
	maxUnit     = 64 << 10
	maxPack     = maxHost + 3*maxUnit + 8204
)

var memberNames = [4]string{"drivecloud-update-supervisor", "drivecloud-bootstrap-auth.socket", "drivecloud-bootstrap-auth.service", "drivecloud-update-forward.service"}

// Member uses stock compatibilityReceiptV2 order, distinct from hostpack's
// canonical manifest field order below. No root filesystem identity implied.
type Member struct {
	Bytes int64  `json:"bytes"`
	Name  string `json:"name"`
	SHA   string `json:"sha256"`
}
type packMember struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	SHA   string `json:"sha256"`
}
type packManifest struct {
	Format  int          `json:"format"`
	Version string       `json:"version"`
	Commit  string       `json:"commit"`
	Files   []packMember `json:"files"`
}

func memberLimit(i int) int64 {
	if i == 0 {
		return maxHost
	}
	return maxUnit
}
func validMembers(m [4]Member) bool {
	for i, f := range m {
		if f.Name != memberNames[i] || f.Bytes < 1 || f.Bytes > memberLimit(i) || !nonzeroHex(f.SHA, 32) {
			return false
		}
	}
	return true
}
func sameUnits(a, b [4]Member) bool {
	if !validMembers(a) || !validMembers(b) || a[0].SHA == b[0].SHA {
		return false
	}
	for i := 1; i < 4; i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// preinstallMembersMatch compares authenticated members. Exact signed base2
// is needed for its supervisor exclusion instead of inventing a digest.
// Signed7 is the actual intended host predecessor (not publication seq8).
// This structural comparison is not independent proof of new build provenance.
func preinstallMembersMatch(base, old, next [4]Member) bool {
	return validMembers(base) && old[0].SHA == old7SupervisorSHA &&
		newSupervisorDigestOK(next[0].SHA) && next[0].SHA != base[0].SHA && sameUnits(old, next)
}

// decodePack is pure structural/member digest validation. Only inspectSignedHostPack
// also proves signed outer identity, ELF section topology and executable shapes.
func decodePack(pack []byte, version, commit string) ([4]Member, [][]byte, error) {
	var out [4]Member
	if (version != "2.0.2" && version != "2.0.7" && version != "2.0.10") || !nonzeroHex(commit, 20) ||
		len(pack) < 12 || len(pack) > maxPack || string(pack[:8]) != packMagic {
		return out, nil, errRefused
	}
	n := int(binary.LittleEndian.Uint32(pack[8:12]))
	if n < 1 || n > 8192 || n > len(pack)-12 {
		return out, nil, errRefused
	}
	var m packManifest
	if up.CanonicalDecode(pack[12:12+n], &m) != nil || m.Format != 1 || m.Version != version || m.Commit != commit ||
		len(m.Files) != 4 {
		return out, nil, errRefused
	}
	rem := pack[12+n:]
	var blobs [][]byte
	for i, f := range m.Files {
		if f.Name != memberNames[i] || f.Bytes < 1 || f.Bytes > memberLimit(i) ||
			f.Bytes > int64(len(rem)) || !nonzeroHex(f.SHA, 32) {
			return [4]Member{}, nil, errRefused
		}
		b := rem[:int(f.Bytes)]
		if sha(b) != f.SHA {
			return [4]Member{}, nil, errRefused
		}
		out[i] = Member{f.Bytes, f.Name, f.SHA}
		blobs = append(blobs, b)
		rem = rem[int(f.Bytes):]
	}
	if len(rem) != 0 || !validMembers(out) {
		return [4]Member{}, nil, errRefused
	}
	return out, blobs, nil
}

func executableShape(raw []byte, mainpath string) error {
	return executableShapeReader(bytes.NewReader(raw), int64(len(raw)), mainpath)
}
func executableShapeReader(r io.ReaderAt, size int64, mainpath string) error {
	if size < 64 || size > maxOuter {
		return errRefused
	}
	ef, e := elf.NewFile(r)
	if e != nil {
		return errRefused
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Data != elf.ELFDATA2LSB || ef.Machine != elf.EM_AARCH64 ||
		(ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN) {
		return errRefused
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP || p.Off > uint64(size) || p.Filesz > uint64(size)-p.Off {
			return errRefused
		}
	}
	bi, e := buildinfo.Read(r)
	if e != nil || bi.Path != mainpath || bi.Main.Path != "telecloud" {
		return errRefused
	}
	settings := map[string]string{}
	for _, s := range bi.Settings {
		if _, ok := settings[s.Key]; ok {
			return errRefused
		}
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != "linux" || settings["GOARCH"] != "arm64" || settings["CGO_ENABLED"] != "0" || settings["-tags"] != "" {
		return errRefused
	}
	return nil
}
func inspectSignedHostPack(raw []byte, a up.Artifact, version, commit string) ([4]Member, error) {
	return inspectSignedHostPackReader(bytes.NewReader(raw), int64(len(raw)), a, version, commit)
}

// Read the signed outer digest without allocating a potentially 100MB ELF.
// Only the bounded hostpack section is materialized, one release at a time.
func inspectSignedHostPackReader(r io.ReaderAt, size int64, a up.Artifact, version, commit string) ([4]Member, error) {
	var bad [4]Member
	if a.OS != "linux" || a.Arch != "arm64" || a.Name != "drivecloud-v2-linux-arm64" || a.Bytes < 64 || a.Bytes > maxOuter ||
		size != a.Bytes || !nonzeroHex(a.SHA256, 32) || r == nil {
		return bad, errRefused
	}
	h := sha256.New()
	n, e := io.Copy(h, io.NewSectionReader(r, 0, size))
	if e != nil || n != size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 || executableShapeReader(r, size, "telecloud") != nil {
		return bad, errRefused
	}
	ef, e := elf.NewFile(r)
	if e != nil {
		return bad, errRefused
	}
	defer ef.Close()
	var found *elf.Section
	for _, s := range ef.Sections {
		if s.Name == sectionName {
			if found != nil {
				return bad, errRefused
			}
			found = s
		}
	}
	if found == nil || found.Type != elf.SHT_PROGBITS || found.Flags != 0 || found.Addr != 0 || found.Addralign != 1 ||
		found.Offset > uint64(size) || found.Size > uint64(size)-found.Offset || found.Size < 12 || found.Size > maxPack {
		return bad, errRefused
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP || p.Off > uint64(size) || p.Filesz > uint64(size)-p.Off {
			return bad, errRefused
		}
		if p.Filesz > 0 && found.Offset < p.Off+p.Filesz && p.Off < found.Offset+found.Size {
			return bad, errRefused
		}
	}
	pack := make([]byte, int(found.Size))
	if n, e := r.ReadAt(pack, int64(found.Offset)); e != nil || n != len(pack) {
		return bad, errRefused
	}
	members, blobs, e := decodePack(pack, version, commit)
	if e != nil || len(blobs) != 4 || executableShape(blobs[0], "telecloud/cmd/drivecloud-update-supervisor") != nil {
		return bad, errRefused
	}
	if version == "2.0.10" && !newSupervisorDigestOK(members[0].SHA) {
		return bad, errRefused
	}
	return members, nil
}
