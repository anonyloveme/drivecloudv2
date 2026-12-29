package main

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The fixtures are static ARM64 ELFs built by the same Go toolchain, without
// network, and are never executed. This exercises actual outer hash checking,
// detached section layout and exact four-file extraction, including on Windows.
func TestOfflineELFHostPack(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	put(filepath.Join(root, "go.mod"), "module telecloud\n\ngo 1.26\n")
	put(filepath.Join(root, "main.go"), "package main\nfunc main(){}\n")
	put(filepath.Join(root, "cmd", "drivecloud-update-supervisor", "main.go"), "package main\nfunc main(){}\n")
	bin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := func(target, path string) {
		t.Helper()
		cmd := exec.Command(bin, "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", path, target)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "GOARM64=v8.0", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%s: %s", e, b)
		}
	}
	app := filepath.Join(root, "app.elf")
	host := filepath.Join(root, "supervisor.elf")
	packed := filepath.Join(root, "release.elf")
	build(".", app)
	build("./cmd/drivecloud-update-supervisor", host)
	for _, n := range names[1:] {
		put(filepath.Join(root, n), n+"\n")
	}
	version, commit := "2.0.2", strings.Repeat("a", 40)
	if e := run([]string{"pack", app, host, root, version, commit, packed}); e != nil {
		t.Fatal(e)
	}
	if e := run([]string{"pack", app, host, root, version, commit, packed}); e == nil {
		t.Fatal("overwrote built artifact")
	}
	read := func(p string) []byte {
		t.Helper()
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	b := read(packed)
	ed, e := elf.NewFile(bytes.NewReader(b))
	if e != nil {
		t.Fatal(e)
	}
	sc := ed.Section(section)
	if sc == nil || sc.Flags != 0 || sc.Type != elf.SHT_PROGBITS {
		t.Fatal("not a non-loadable host section")
	}
	if _, e = addSection(b, []byte("duplicate")); e == nil {
		t.Fatal("duplicate section accepted")
	}
	extract := func(src, sha, size, dir string) error {
		return run([]string{"extract", src, sha, size, version, commit, dir})
	}
	out := filepath.Join(root, "isolated")
	sz := strconv.Itoa(len(b))
	digest := hash(b)
	if e = extract(packed, strings.Repeat("0", 64), sz, out); e == nil {
		t.Fatal("unverified release accepted")
	}
	if e = extract(packed, digest, "1", out); e == nil {
		t.Fatal("wrong outer size accepted")
	}
	if e = extract(packed, digest, sz, out); e != nil {
		t.Fatal(e)
	}
	if e = extract(packed, digest, sz, out); e == nil {
		t.Fatal("reused output dir")
	}
	files, e := os.ReadDir(out)
	if e != nil || len(files) != len(names) {
		t.Fatal("unexpected extracted set")
	}
	for i, n := range names {
		in := filepath.Join(root, n)
		if i == 0 {
			in = host
		}
		if !bytes.Equal(read(in), read(filepath.Join(out, n))) {
			t.Fatal(n)
		}
	}
	broken := append([]byte(nil), b...)
	broken[sc.Offset+sc.Size-1] ^= 1
	if _, e = fromELF(broken, version, commit); e == nil {
		t.Fatal("corrupted inner payload accepted")
	}
}
