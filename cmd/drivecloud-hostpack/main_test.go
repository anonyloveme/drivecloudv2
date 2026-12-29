package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func TestManifestRoundTrip(t *testing.T) {
	v, c := "2.0.2", strings.Repeat("b", 40)
	f := [][]byte{[]byte("fake-host"), []byte("socket"), []byte("service"), []byte("forward")}
	p, e := encode(v, c, f)
	if e != nil {
		t.Fatal(e)
	}
	g, e := decode(p, v, c)
	if e != nil {
		t.Fatal(e)
	}
	for i := range f {
		if !bytes.Equal(g[i], f[i]) {
			t.Fatal(i)
		}
	}
	if _, e := decode(p, "2.0.3", c); e == nil {
		t.Fatal("wrong release")
	}
	if _, e := decode(p, v, strings.Repeat("c", 40)); e == nil {
		t.Fatal("wrong commit")
	}
	cases := [][]byte{nil, p[:11], p[:len(p)-1], append(append([]byte(nil), p...), 0), bytes.Replace(p, []byte("socket"), []byte("s0cket"), 1), bytes.Replace(p, []byte("drivecloud-update-supervisor"), bytes.Repeat([]byte("/"), len(names[0])), 1)}
	for _, r := range cases {
		if _, e = decode(r, v, c); e == nil {
			t.Fatal("accepted mutation")
		}
	}
	raw := append([]byte(nil), p...)
	binary.LittleEndian.PutUint32(raw[8:12], 0xffffffff)
	if _, e = decode(raw, v, c); e == nil {
		t.Fatal("length overflow")
	}
	for i := range p {
		q := append([]byte(nil), p...)
		q[i] ^= 0x01
		if _, e = decode(q, v, c); e == nil {
			t.Fatal(fmt.Sprintf("accepted bit mutation at %d", i))
		}
	}
}
func TestRefuseUnverifiedArtifact(t *testing.T) {
	if e := run([]string{"extract", "missing", strings.Repeat("x", 64), "123", "2.0.2", strings.Repeat("a", 40), "unused"}); e == nil {
		t.Fatal("missing hash")
	}
	if _, e := addSection([]byte("not ELF"), []byte{1}); e == nil {
		t.Fatal("accepted invalid ELF")
	}
}
