package hostclient

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

var errWriter = errors.New("writer_control_unverified")

type WriterJob struct{ ID, ArtifactSHA string }

func canonHex(v string, n int) bool {
	if len(v) != n {
		return false
	}
	b, e := hex.DecodeString(v)
	return e == nil && hex.EncodeToString(b) == v
}
func (j WriterJob) valid() bool { return canonHex(j.ID, 32) && canonHex(j.ArtifactSHA, 64) }

type writerReq struct {
	Protocol int    `json:"protocol"`
	Command  string `json:"command"`
	Job      string `json:"job_id"`
	SHA      string `json:"artifact_sha256"`
}
type WriterState struct {
	Protocol                int             `json:"protocol"`
	OK                      bool            `json:"ok"`
	Error                   string          `json:"error"`
	Job                     string          `json:"job_id"`
	SHA                     string          `json:"artifact_sha256"`
	Fenced                  bool            `json:"fenced"`
	Active                  int             `json:"active"`
	Coverage                map[string]bool `json:"coverage"`
	ReadyToStop             bool            `json:"ready_to_stop"`
	TelegramSessionMayFlush bool            `json:"telegram_session_may_flush"`
	ReadyToRelease          bool            `json:"ready_to_release"`
}

var writerKinds = [...]string{"api", "webdav", "s3", "vault", "upload", "remote_worker", "google", "telegram", "maintenance_jobs", "backup"}

func checkWriterFrame(kind string, j WriterJob, b []byte) (s WriterState, e error) {
	if !writerOperation(kind, j) || len(b) == 0 || len(b) > 4096 || json.Unmarshal(b, &s) != nil {
		return WriterState{}, errWriter
	}
	exact, e := json.Marshal(s)
	if e != nil || !bytes.Equal(exact, b) || s.Protocol != 1 || !s.OK || s.Error != "" || s.Active < 0 || s.Coverage == nil || len(s.Coverage) != len(writerKinds) || !s.TelegramSessionMayFlush || s.Coverage["telegram"] {
		return WriterState{}, errWriter
	}
	for _, k := range writerKinds {
		if _, ok := s.Coverage[k]; !ok {
			return WriterState{}, errWriter
		}
	}
	switch kind {
	case "discover":
		if s.Fenced {
			if !(WriterJob{s.Job, s.SHA}).valid() {
				return WriterState{}, errWriter
			}
		} else if s.Job != "" || s.SHA != "" || s.ReadyToStop || s.ReadyToRelease {
			return WriterState{}, errWriter
		}
	case "status", "fence":
		if !s.Fenced || s.Job != j.ID || s.SHA != j.ArtifactSHA {
			return WriterState{}, errWriter
		}
	case "release":
		if s.Fenced || s.Job != "" || s.SHA != "" || s.ReadyToStop || s.ReadyToRelease {
			return WriterState{}, errWriter
		}
	default:
		return WriterState{}, errWriter
	}
	return s, nil
}

// GracefulStopReady is an application intake observation only. It is NOT a
// stopped process, a whole-volume consistency proof, or a broker fence.
func (s WriterState) GracefulStopReady(j WriterJob) bool {
	if !j.valid() || s.Protocol != 1 || !s.OK || s.Error != "" || !s.Fenced || s.Job != j.ID || s.SHA != j.ArtifactSHA || s.Active != 0 || !s.ReadyToStop || !s.ReadyToRelease || !s.TelegramSessionMayFlush || len(s.Coverage) != len(writerKinds) {
		return false
	}
	for _, k := range writerKinds {
		v, ok := s.Coverage[k]
		if !ok || v != (k != "telegram") {
			return false
		}
	}
	return true
}
func writerExchange(c io.ReadWriter, kind string, j WriterJob) (WriterState, error) {
	if !writerOperation(kind, j) {
		return WriterState{}, errWriter
	}
	wire := kind
	if kind == "discover" {
		wire = "status"
	}
	b, e := json.Marshal(writerReq{1, wire, j.ID, j.ArtifactSHA})
	if e != nil {
		return WriterState{}, errWriter
	}
	frame := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(b)))
	copy(frame[4:], b)
	n, e := c.Write(frame)
	if e != nil || n != len(frame) {
		return WriterState{}, errWriter
	}
	var head [4]byte
	if _, e := io.ReadFull(c, head[:]); e != nil {
		return WriterState{}, errWriter
	}
	size := binary.BigEndian.Uint32(head[:])
	if size == 0 || size > 4096 {
		return WriterState{}, errWriter
	}
	b = make([]byte, size)
	if _, e := io.ReadFull(c, b); e != nil {
		return WriterState{}, errWriter
	}
	return checkWriterFrame(kind, j, b)
}

// Discover is a private, read-only empty-identity status query. It never authorizes mutations.
func writerOperation(kind string, j WriterJob) bool {
	if kind == "discover" {
		return j == (WriterJob{})
	}
	return j.valid() && (kind == "fence" || kind == "status" || kind == "release")
}
