package hostclient

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"telecloud/updater/gateway"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func recoverIDs() (RoutePin, tx.Identity, tx.Identity) {
	h := func(s string, n int) string { return strings.Repeat(s, n) }
	old := tx.Identity{Sequence: 1, Version: "2.0.1", Commit: h("1", 40), Schema: 1, ManifestSHA256: h("2", 64), ArtifactSHA256: h("3", 64), ArtifactBytes: 123}
	next := tx.Identity{Sequence: 2, Version: "2.0.2", Commit: h("4", 40), Schema: 1, ManifestSHA256: h("5", 64), ArtifactSHA256: h("6", 64), ArtifactBytes: 321}
	return RoutePin{h("7", 32), old.ArtifactSHA256, h("8", 32), 10}, old, next
}
func TestRecoveryJournalExactIrreversible(t *testing.T) {
	p, old, next := recoverIDs()
	j := tx.Job{ID: p.Job, Old: old, Next: next, Phase: tx.RollbackPending, UpdatedUnix: 1}
	s := tx.State{Format: 1, Revision: 1, Installed: old, Highest: next, Job: &j}
	if !recoveryJournal(s, p.Job, old, next, false) {
		t.Fatal("correct preactivation")
	}
	for _, q := range []tx.Phase{tx.Accepted, tx.TrialPending, tx.OpenPending, tx.ManualRecovery, tx.RolledBack, tx.Complete} {
		j.Phase = q
		if recoveryJournal(s, p.Job, old, next, false) {
			t.Fatal(q)
		}
	}
	j.Phase = tx.RollbackPending
	j.Irreversible = true
	if recoveryJournal(s, p.Job, old, next, false) || recoveryJournal(s, p.Job, old, next, true) {
		t.Fatal("irreversible marker")
	}
	j.Phase = tx.OpenPending
	j.SnapshotSHA256 = strings.Repeat("9", 64)
	if !recoveryJournal(s, p.Job, old, next, true) {
		t.Fatal("exact quarantine")
	}
	s.Installed = next
	if recoveryJournal(s, p.Job, old, next, true) {
		t.Fatal("completed new identity")
	}
	for _, ph := range []tx.Phase{tx.MaintPending, tx.Draining, tx.StopPending, tx.SnapshotPending, tx.TrialPending} {
		if recoveryMayReopenRunning(ph, true) {
			t.Fatal("possible signal delivery", ph)
		}
	}
	if !recoveryMayReopenRunning(tx.StopPending, false) || recoveryMayReopenRunning(tx.SnapshotPending, false) || recoveryMayReopenRunning(tx.TrialPending, false) {
		t.Fatal("stop receipt barrier")
	}
}
func TestRecoveryQuarantineExactEpochAndNoOpen(t *testing.T) {
	p, _, next := recoverIDs()
	c := context.Background()
	v := gateway.ControlResponse{Protocol: 1, OK: true, Boot: p.Boot, Status: gateway.Status{Open: true, Epoch: p.OpenEpoch + 2, ReleaseSHA: next.ArtifactSHA256}}
	calls := []string{}
	allow := true
	lost := false
	holder := p.Job
	wire := func(_ context.Context, q gateway.ControlRequest) (gateway.ControlResponse, error) {
		calls = append(calls, q.Command)
		if q.Command == "status" {
			return v, nil
		}
		if q.Boot != v.Boot || q.Transaction != holder || q.Epoch != v.Status.Epoch || q.ReleaseSHA != v.Status.ReleaseSHA {
			return gateway.ControlResponse{}, errRoute
		}
		switch q.Command {
		case "fence":
			if !v.Status.Open {
				return gateway.ControlResponse{}, errRoute
			}
			v.Status.Open = false
			v.Status.Epoch++
			if lost {
				return gateway.ControlResponse{}, errors.New("lost ack")
			}
		case "drain":
			if v.Status.Open {
				return gateway.ControlResponse{}, errRoute
			}
		default:
			t.Fatal("forbidden open/mutation", q.Command)
		}
		return v, nil
	}
	r := Router{wire, time.Now}
	authorize := func(context.Context) error {
		if !allow {
			return errRoute
		}
		return nil
	}
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) != nil || !reflect.DeepEqual(calls, []string{"status", "fence", "drain"}) {
		t.Fatal(calls)
	}
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) != nil || !reflect.DeepEqual(calls, []string{"status", "drain"}) {
		t.Fatal("idempotent quarantine", calls)
	}
	v.Status.Open = true
	v.Status.Epoch = p.OpenEpoch + 2
	lost = true
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) == nil || !reflect.DeepEqual(calls, []string{"status", "fence"}) {
		t.Fatal("lost ack must not resend", calls)
	}
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) != nil || !reflect.DeepEqual(calls, []string{"status", "drain"}) {
		t.Fatal("reconcile observed closed", calls)
	}
	v.Status.ReleaseSHA = p.Old
	v.Status.Epoch = p.OpenEpoch + 1
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) != nil || !reflect.DeepEqual(calls, []string{"status", "drain"}) {
		t.Fatal("pre-open maintained", calls)
	}
	v.Status.Epoch = p.OpenEpoch + 99
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) == nil || !reflect.DeepEqual(calls, []string{"status"}) {
		t.Fatal("wrong epoch", calls)
	}
	v.Status.Epoch = p.OpenEpoch + 1
	holder = strings.Repeat("e", 32)
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) == nil || !reflect.DeepEqual(calls, []string{"status", "drain"}) {
		t.Fatal("foreign holder", calls)
	}
	allow = false
	calls = nil
	if r.QuarantineNext(c, p, next.ArtifactSHA256, authorize) == nil || len(calls) != 0 {
		t.Fatal("unauthorized dispatched")
	}
}
func TestRecoverySequenceNoLaterMutationAfterFailure(t *testing.T) {
	expected := []string{"trial", "old", "worker", "writers", "private", "open", "public"}
	for deny := -1; deny < len(expected); deny++ {
		seen := []string{}
		allowed := true
		step := func(n int) CandidateCheckPortable {
			return func(context.Context) error {
				seen = append(seen, expected[n])
				if n == deny {
					return errRoute
				}
				return nil
			}
		}
		s := recoverySteps{prove: func(context.Context) error {
			if !allowed {
				return errRoute
			}
			return nil
		}, trial: step(0), old: step(1), worker: step(2), writers: step(3), private: step(4), open: step(5), public: step(6)}
		e := s.run(context.Background())
		if deny < 0 {
			if e != nil || !reflect.DeepEqual(seen, expected) {
				t.Fatal(seen, e)
			}
		} else if e == nil || !reflect.DeepEqual(seen, expected[:deny+1]) {
			t.Fatal(deny, seen)
		}
		seen = nil
		allowed = false
		if s.run(context.Background()) == nil || len(seen) != 0 {
			t.Fatal("invalid ledger dispatch")
		}
	}
}
func TestRecoveryWriterDiscoverOnlyStatusAndExplicitMarker(t *testing.T) {
	j, s := goodWriter()
	b, _ := json.Marshal(s)
	if _, e := checkWriterFrame("discover", WriterJob{}, b); e != nil {
		t.Fatal(e)
	}
	if _, e := checkWriterFrame("discover", j, b); e == nil {
		t.Fatal("nonempty discover")
	}
	if _, e := checkWriterFrame("release", WriterJob{}, b); e == nil {
		t.Fatal("empty mutation")
	}
	s.Fenced = false
	s.ReadyToStop = false
	s.ReadyToRelease = false
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("discover", WriterJob{}, b); e == nil {
		t.Fatal("unfenced response falsely keeps holder")
	}
	s.Job = ""
	s.SHA = ""
	b, _ = json.Marshal(s)
	if _, e := checkWriterFrame("discover", WriterJob{}, b); e != nil {
		t.Fatal("untouched both marker fields empty")
	}
}
