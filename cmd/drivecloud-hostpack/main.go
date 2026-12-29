// Package main builds and opens DriveCloud's non-executable host payload section.
// The caller must obtain the outer ELF hash, length, version and commit from
// an independently authenticated product manifest. This tool never installs or
// executes the payload, and its input may not supply its own trust anchor.
package main

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

const section = ".drivecloud.host.v1"
const magic = "DCHOST01"
const maxOuter = 256 << 20
const maxHost = 96 << 20
const maxUnit = 64 << 10

var names = [...]string{"drivecloud-update-supervisor", "drivecloud-bootstrap-auth.socket", "drivecloud-bootstrap-auth.service", "drivecloud-update-forward.service"}
var le = binary.LittleEndian
var refused = errors.New("host package refused")
var versionRE = regexp.MustCompile(`^2\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

type member struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
	SHA   string `json:"sha256"`
}
type manifest struct {
	Format  int      `json:"format"`
	Version string   `json:"version"`
	Commit  string   `json:"commit"`
	Files   []member `json:"files"`
}

func hash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func limit(i int) int {
	if i == 0 {
		return maxHost
	}
	return maxUnit
}
func bounded(path string, max int) ([]byte, error) {
	l, e := os.Lstat(path)
	if e != nil || !l.Mode().IsRegular() || l.Size() < 1 || l.Size() > int64(max) {
		return nil, refused
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !os.SameFile(l, s) || s.Size() != l.Size() {
		return nil, refused
	}
	b, e := io.ReadAll(io.LimitReader(f, l.Size()+1))
	if e != nil || int64(len(b)) != l.Size() {
		return nil, refused
	}
	return b, nil
}
func shape(b []byte, mainpath string) error {
	if len(b) < 64 || len(b) > maxOuter {
		return refused
	}
	ef, e := elf.NewFile(bytes.NewReader(b))
	if e != nil {
		return refused
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Data != elf.ELFDATA2LSB || ef.Machine != elf.EM_AARCH64 || (ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN) {
		return refused
	}
	for _, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			return refused
		}
	}
	bi, e := buildinfo.Read(bytes.NewReader(b))
	if e != nil || bi.Path != mainpath || bi.Main.Path != "telecloud" {
		return refused
	}
	settings := map[string]string{}
	for _, s := range bi.Settings {
		if _, ok := settings[s.Key]; ok {
			return refused
		}
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != "linux" || settings["GOARCH"] != "arm64" || settings["CGO_ENABLED"] != "0" || settings["-tags"] != "" {
		return refused
	}
	return nil
}
func encode(v, c string, blobs [][]byte) ([]byte, error) {
	if !versionRE.MatchString(v) || !commitRE.MatchString(c) || len(blobs) != len(names) {
		return nil, refused
	}
	m := manifest{Format: 1, Version: v, Commit: c}
	for i, b := range blobs {
		if len(b) < 1 || len(b) > limit(i) {
			return nil, refused
		}
		m.Files = append(m.Files, member{names[i], len(b), hash(b)})
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return nil, e
	}
	var w bytes.Buffer
	w.WriteString(magic)
	var n [4]byte
	le.PutUint32(n[:], uint32(len(raw)))
	w.Write(n[:])
	w.Write(raw)
	for _, b := range blobs {
		w.Write(b)
	}
	return w.Bytes(), nil
}
func decode(pack []byte, v, c string) ([][]byte, error) {
	if !versionRE.MatchString(v) || !commitRE.MatchString(c) || len(pack) < 12 || string(pack[:8]) != magic {
		return nil, refused
	}
	n := int(le.Uint32(pack[8:12]))
	if n < 1 || n > 8192 || n > len(pack)-12 {
		return nil, refused
	}
	raw := pack[12 : 12+n]
	var m manifest
	if json.Unmarshal(raw, &m) != nil || m.Format != 1 || m.Version != v || m.Commit != c || len(m.Files) != len(names) {
		return nil, refused
	}
	canonical, e := json.Marshal(m)
	if e != nil || !bytes.Equal(raw, canonical) {
		return nil, refused
	}
	rem := pack[12+n:]
	var out [][]byte
	for i, f := range m.Files {
		if f.Name != names[i] || f.Bytes < 1 || f.Bytes > limit(i) || f.Bytes > len(rem) || !digestRE.MatchString(f.SHA) {
			return nil, refused
		}
		b := rem[:f.Bytes]
		if hash(b) != f.SHA {
			return nil, refused
		}
		out = append(out, b)
		rem = rem[f.Bytes:]
	}
	if len(rem) != 0 {
		return nil, refused
	}
	return out, nil
}

// Extend the section table without changing any original program header or
// PT_LOAD bytes except the ELF header's section-table pointer/count. No
// toolchain-specific objcopy, compressed archive, or runtime unpacker.
func addSection(app, payload []byte) ([]byte, error) {
	if len(app) < 64 || len(app) > maxOuter || len(payload) == 0 || len(payload) > maxHost+3*maxUnit+8204 {
		return nil, refused
	}
	ef, e := elf.NewFile(bytes.NewReader(app))
	if e != nil {
		return nil, refused
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Data != elf.ELFDATA2LSB || ef.Machine != elf.EM_AARCH64 || ef.Section(section) != nil {
		return nil, refused
	}
	shoff := le.Uint64(app[40:48])
	count := int(le.Uint16(app[60:62]))
	idx := int(le.Uint16(app[62:64]))
	if le.Uint16(app[58:60]) != 64 || count < 1 || count >= 0xfeff || idx < 1 || idx >= count || count != len(ef.Sections) || shoff > uint64(len(app)) || uint64(64*count) > uint64(len(app))-shoff {
		return nil, refused
	}
	table := make([]byte, 64*(count+1))
	copy(table, app[int(shoff):int(shoff)+64*count])
	str := table[64*idx : 64*(idx+1)]
	if le.Uint32(str[4:8]) != uint32(elf.SHT_STRTAB) || le.Uint64(str[8:16]) != 0 {
		return nil, refused
	}
	s, n := le.Uint64(str[24:32]), le.Uint64(str[32:40])
	if n < 1 || n > 1<<20 || s > uint64(len(app)) || n > uint64(len(app))-s || app[s+n-1] != 0 {
		return nil, refused
	}
	if len(app)+len(payload)+int(n)+len(section)+1+7+len(table) > maxOuter {
		return nil, refused
	}
	result := make([]byte, len(app), len(app)+len(payload)+int(n)+len(section)+8+len(table))
	copy(result, app)
	off := len(result)
	result = append(result, payload...)
	so := len(result)
	result = append(result, app[s:s+n]...)
	result = append(result, section...)
	result = append(result, 0)
	le.PutUint64(str[24:32], uint64(so))
	le.PutUint64(str[32:40], n+uint64(len(section)+1))
	for len(result)%8 != 0 {
		result = append(result, 0)
	}
	one := table[64*count:]
	le.PutUint32(one[:4], uint32(n))
	le.PutUint32(one[4:8], uint32(elf.SHT_PROGBITS))
	le.PutUint64(one[24:32], uint64(off))
	le.PutUint64(one[32:40], uint64(len(payload)))
	le.PutUint64(one[48:56], 1)
	le.PutUint64(result[40:48], uint64(len(result)))
	le.PutUint16(result[60:62], uint16(count+1))
	result = append(result, table...)
	return result, nil
}
func fromELF(b []byte, v, c string) ([][]byte, error) {
	if shape(b, "telecloud") != nil {
		return nil, refused
	}
	ef, e := elf.NewFile(bytes.NewReader(b))
	if e != nil {
		return nil, refused
	}
	defer ef.Close()
	var found *elf.Section
	for _, s := range ef.Sections {
		if s.Name == section {
			if found != nil {
				return nil, refused
			}
			found = s
		}
	}
	if found == nil || found.Type != elf.SHT_PROGBITS || found.Flags != 0 || found.Addr != 0 || found.Addralign != 1 || found.Offset > uint64(len(b)) || found.Size > uint64(len(b))-found.Offset {
		return nil, refused
	}
	for _, p := range ef.Progs {
		if p.Off > uint64(len(b)) || p.Filesz > uint64(len(b))-p.Off {
			return nil, refused
		}
		if p.Filesz > 0 && found.Size > 0 && found.Offset < p.Off+p.Filesz && p.Off < found.Offset+found.Size {
			return nil, refused
		}
	}
	out, e := decode(b[found.Offset:found.Offset+found.Size], v, c)
	if e != nil || shape(out[0], "telecloud/cmd/drivecloud-update-supervisor") != nil {
		return nil, refused
	}
	return out, nil
}
func exclusive(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}
func run(a []string) error {
	if len(a) == 7 && a[0] == "pack" { // pack app host units-dir version commit new-ELF
		app, e := bounded(a[1], maxOuter)
		if e != nil || shape(app, "telecloud") != nil {
			return refused
		}
		var blobs [][]byte
		for i, name := range names {
			p := a[2]
			if i != 0 {
				p = filepath.Join(a[3], name)
			}
			b, e := bounded(p, limit(i))
			if e != nil {
				return e
			}
			blobs = append(blobs, b)
		}
		if shape(blobs[0], "telecloud/cmd/drivecloud-update-supervisor") != nil {
			return refused
		}
		p, e := encode(a[4], a[5], blobs)
		if e != nil {
			return e
		}
		b, e := addSection(app, p)
		if e != nil {
			return e
		}
		if _, e = fromELF(b, a[4], a[5]); e != nil {
			return e
		}
		return exclusive(a[6], b)
	}
	if len(a) == 7 && a[0] == "extract" { // extract signed-ELF expected-outer-SHA expected-size version commit new-private-directory
		size, e := strconv.Atoi(a[3])
		if e != nil || size < 64 || size > maxOuter || strconv.Itoa(size) != a[3] || !digestRE.MatchString(a[2]) {
			return refused
		}
		b, e := bounded(a[1], size)
		if e != nil || len(b) != size || hash(b) != a[2] {
			return refused
		}
		files, e := fromELF(b, a[4], a[5])
		if e != nil {
			return e
		}
		// Parent must be an operator-controlled directory; freshly staged files
		// are not executable. A failed partial directory must never be installed.
		if e = os.Mkdir(a[6], 0700); e != nil {
			return e
		}
		for i, p := range files {
			if e = exclusive(filepath.Join(a[6], names[i]), p); e != nil {
				return e
			}
		}
		for i, p := range files {
			fmt.Printf("%s  %s\n", hash(p), names[i])
		}
		return nil
	}
	return errors.New("usage: pack app host units-dir version commit new-ELF | extract signed-ELF verified-outer-sha verified-size version commit new-private-directory")
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
