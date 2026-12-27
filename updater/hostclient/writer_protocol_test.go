package hostclient

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func goodWriter() (WriterJob, WriterState) {
	j := WriterJob{strings.Repeat("a", 32), strings.Repeat("b", 64)}
	s := WriterState{1, true, "", j.ID, j.ArtifactSHA, true, 0, map[string]bool{}, true, true, true}
	for _, k := range writerKinds {
		s.Coverage[k] = k != "telegram"
	}
	return j, s
}

type fixtureWire struct {
	bytes.Buffer
	sent []byte
}

func (c *fixtureWire) Write(b []byte) (int, error) {
	c.sent = append([]byte(nil), b...)
	return len(b), nil
}
func TestCanonicalWriterExchange(t *testing.T) {
	j, s := goodWriter()
	b, _ := json.Marshal(s)
	w := &fixtureWire{}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	w.Buffer.Write(h[:])
	w.Buffer.Write(b)
	r, e := writerExchange(w, "status", j)
	if e != nil || !r.GracefulStopReady(j) {
		t.Fatal("status")
	}
	q, _ := json.Marshal(writerReq{1, "status", j.ID, j.ArtifactSHA})
	if int(binary.BigEndian.Uint32(w.sent)) != len(q) || string(w.sent[4:]) != string(q) {
		t.Fatal("canonical request")
	}
}
func TestWriterGateCoverage(t *testing.T) {
	for _, k := range writerKinds {
		j, s := goodWriter()
		s.Coverage[k] = !s.Coverage[k]
		if s.GracefulStopReady(j) {
			t.Fatalf("incorrect coverage: %s", k)
		}
	}
	j, s := goodWriter()
	s.Active = 1
	if s.GracefulStopReady(j) {
		t.Fatal("active")
	}
	s.Active = 0
	s.TelegramSessionMayFlush = false
	if s.GracefulStopReady(j) {
		t.Fatal("session assurance")
	}
}
func TestWriterRejectWrongScopeOrFrame(t *testing.T) {
	j, s := goodWriter()
	b, _ := json.Marshal(s)
	for _, q := range [][]byte{append(b, ' '), append([]byte("{\"ok\":true,"), b[1:]...), []byte("{}")} {
		if _, e := checkWriterFrame("fence", j, q); e == nil {
			t.Fatal("frame")
		}
	}
	s.Job = strings.Repeat("0", 32)
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("status", j, b); e == nil {
		t.Fatal("other job")
	}
	j, s = goodWriter()
	delete(s.Coverage, "backup")
	s.Coverage["extra"] = true
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("fence", j, b); e == nil {
		t.Fatal("unknown kind")
	}
	j, s = goodWriter()
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("release", j, b); e == nil {
		t.Fatal("wrong release")
	}
	s.Fenced = false
	s.ReadyToStop = false
	s.ReadyToRelease = false
	s.Job = ""
	s.SHA = ""
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("release", j, b); e != nil {
		t.Fatal("valid release")
	}
}
