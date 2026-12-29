//go:build linux

package lifecycle

import (
	"encoding/json"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestProjectionRequestStrict(t *testing.T) {
	h := strings.Repeat("a", 64)
	b := projectionBinding{StateSHA: h, ProfileSHA: h, ExtensionSHA: h, ActorSHA: h, CredentialSHA: h, BootID: "00000000-0000-0000-0000-000000000000", SupervisorSHA: h, Revision: 1, SupervisorDev: 1, SupervisorIno: 1}
	r := projectionRequest{1, b, h, h, 100, 120}
	if !validProjectionRequest(r, 100) {
		t.Fatal("settled")
	}
	if validProjectionRequest(r, 120) || validProjectionRequest(r, 99) {
		t.Fatal("expiry")
	}
	r.Binding.Job = strings.Repeat("b", 32)
	r.Binding.Phase = "preparing"
	if !validProjectionRequest(r, 101) {
		t.Fatal("active")
	}
	r.Binding.Phase = "run-any-command"
	if validProjectionRequest(r, 101) {
		t.Fatal("phase")
	}
	r.Binding.Phase = "preparing"
	raw, _ := json.Marshal(r)
	raw = append(raw[:len(raw)-1], []byte(`,"Path":"/home"}`)...)
	var got projectionRequest
	if up.CanonicalDecode(raw, &got) == nil {
		t.Fatal("arbitrary field")
	}
	r.Nonce = ""
	if validProjectionRequest(r, 101) {
		t.Fatal("nonce")
	}
}

func TestProjectionStateChain(t *testing.T) {
	mk := func(n uint64, v, c string) tx.Identity {
		return tx.Identity{Sequence: n, Version: v, Commit: strings.Repeat(c, 40), Schema: 1, ManifestSHA256: strings.Repeat(c, 64), ArtifactSHA256: strings.Repeat(c, 64), ArtifactBytes: 1024}
	}
	a, b, c, d := mk(2, "2.0.2", "a"), mk(8, "2.0.8", "b"), mk(9, "2.0.9", "c"), mk(10, "2.0.10", "d")
	j1, j2, j3 := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	proof := func(i tx.Identity) (tx.Identity, string, error) {
		switch i {
		case b:
			return a, j1, nil
		case c:
			return b, j2, nil
		default:
			return tx.Identity{}, "", errProof
		}
	}
	bad := func(i tx.Identity) (tx.Identity, string, error) { return tx.Identity{}, "", errProof }
	state := func(inst, high tx.Identity, j *tx.Job) tx.State {
		return tx.State{Format: 1, Revision: 1, Installed: inst, Highest: high, Job: j}
	}
	job := func(id string, old, next tx.Identity, ph tx.Phase) *tx.Job {
		return &tx.Job{ID: id, Old: old, Next: next, Phase: ph}
	}
	for _, v := range []tx.State{state(a, a, nil), state(a, b, job(j1, a, b, tx.Accepted)), state(b, b, job(j1, a, b, tx.Complete)), state(b, c, job(j2, b, c, tx.Accepted)), state(c, c, job(j2, b, c, tx.Complete)), state(c, d, job(j3, c, d, tx.RolledBack))} {
		if !projectionStateAccepted(v, a, b, proof) {
			t.Fatal("valid state rejected", v)
		}
	}
	bogus := b
	bogus.Commit = strings.Repeat("d", 40)
	for _, v := range []tx.State{state(bogus, bogus, nil), state(a, c, job(j2, a, c, tx.Accepted)), state(c, c, job(j1, a, c, tx.Complete)), state(d, d, nil)} {
		if projectionStateAccepted(v, a, b, proof) {
			t.Fatal("bogus state accepted")
		}
	}
	if projectionStateAccepted(state(b, b, nil), a, b, bad) {
		t.Fatal("uncompleted firstB")
	}
}

func TestProjectionPendingConfiguration(t *testing.T) {
	for _, v := range []struct {
		extension, pending bool
		extErr, pendingErr bool
		enabled, fail      bool
		calls              int
	}{{false, false, false, false, false, false, 1}, {false, true, false, false, true, false, 1}, {true, false, false, true, true, false, 0}, {false, true, true, false, false, true, 0}, {false, false, false, true, false, true, 1}} {
		calls := 0
		on, e := projectionConfiguration(func() (bool, error) {
			if v.extErr {
				return false, errProof
			}
			return v.extension, nil
		}, func() (bool, error) {
			calls++
			if v.pendingErr {
				return false, errProof
			}
			return v.pending, nil
		})
		if on != v.enabled || (e != nil) != v.fail || calls != v.calls {
			t.Fatal("configuration gate", v)
		}
	}
}
