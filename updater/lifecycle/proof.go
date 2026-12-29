// Package lifecycle binds the private operator journal to pinned app identities.
// It is a host component, never imported by the network-facing app.
package lifecycle

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"telecloud/releaseprobe"
	"telecloud/stageguard"
	tx "telecloud/updater/transaction"
	"time"
)

var errProof = errors.New("release_lifecycle_proof_unavailable")

func hash(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func fresh() (string, error) {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}
func hexN(v string, n int) bool {
	b, e := hex.DecodeString(v)
	return e == nil && len(v) == n && hex.EncodeToString(b) == v && !bytes.Equal(b, make([]byte, len(b)))
}
func fixed(raw []byte, v any) bool {
	if len(raw) < 2 || len(raw) > 8192 || json.Unmarshal(raw, v) != nil {
		return false
	}
	w, e := json.Marshal(v)
	return e == nil && bytes.Equal(w, raw)
}

// Bind every field to trusted release, actual directory inode, and a fresh request.
func offlineReply(raw []byte, req releaseprobe.Request, next tx.Identity, schema string, dev, ino uint64) (tx.Health, error) {
	var got releaseprobe.Response
	if !next.Valid() || req.Protocol != 1 || !hexN(req.Job, 32) || !hexN(req.Nonce, 64) || req.ArtifactSHA != next.ArtifactSHA256 || !hexN(req.SnapshotSHA, 64) || !hexN(schema, 64) || dev == 0 || ino == 0 || !fixed(raw, &got) || !hexN(got.LoginSHA, 64) || got != (releaseprobe.Response{Protocol: 1, Ready: true, Job: req.Job, ArtifactSHA: req.ArtifactSHA, SnapshotSHA: req.SnapshotSHA, Nonce: req.Nonce, Commit: next.Commit, SchemaDigest: schema, LoginSHA: got.LoginSHA, DataDev: dev, DataIno: ino}) {
		return tx.Health{}, errProof
	}
	return tx.Health{Identity: next, SnapshotSHA256: req.SnapshotSHA, Ready: true, Maintenance: true, Offline: true, NoWrites: true, NoSetup: true, NoJobs: true}, nil
}

// Product version/tag and runtime build Version are distinct. Both strings
// come from the approved release profile, never from the socket reply.
func stageReply(raw []byte, id stageguard.Identity, promoted bool, boundary string) (stageguard.Status, error) {
	var got stageguard.Response
	if !id.Valid() || !fixed(raw, &got) || !got.OK || got.Error != "" || got.Status.Identity != id {
		return stageguard.Status{}, errProof
	}
	s := got.Status
	if promoted {
		if s.Phase != "promoted" || !s.PublicHTTPAdmitted || !s.PossibleWritesBoundary || s.ReadyForPrivatePromotion || s.Challenge != "" || !hexN(boundary, 64) || s.ExternalBoundarySHA != boundary {
			return stageguard.Status{}, errProof
		}
	} else {
		if s.Phase != "staged_closed" || s.PublicHTTPAdmitted || s.PossibleWritesBoundary || !s.ReadyForPrivatePromotion || !hexN(s.Challenge, 64) || s.ExternalBoundarySHA != "" || !allEvidence(s.Evidence) {
			return stageguard.Status{}, errProof
		}
	}
	return s, nil
}
func allEvidence(v stageguard.Evidence) bool {
	return v.AdminConfigured && v.AdminHashValid && v.SchemaVerified && v.EmbeddedAssetsVerified && v.ReceiptQuarantineVerified && v.NoUnquarantinedTaskRows && v.NoPendingCleanupJobs && v.CleanupHeld && v.BackupHeld && v.MainTelegramAuthorized && v.MainTelegramRunning && v.MainStorageIdentityVerified && v.LogGroupVerified && v.MainSessionBuffered && v.BotPoolParked && v.RemoteWorkerParked
}

// Only the persisted pre-activation journal authorizes a live candidate, and
// only its separately persisted hash can be sent to the one-shot promote RPC.
func journal(s tx.State, job string, old, next tx.Identity, snapshot string, phase tx.Phase, now time.Time) (string, error) {
	j := s.Job
	if j == nil || !old.Valid() || !next.Valid() || old.Schema != next.Schema || next.Sequence <= old.Sequence || s.Format != 1 || s.Revision == 0 || s.Installed != old || s.Highest != next || j.Old != old || j.Next != next || !hexN(job, 32) || j.ID != job || j.Phase != phase || j.Reason != "" || !hexN(snapshot, 64) || j.SnapshotSHA256 != snapshot || j.UpdatedUnix < 1 || now.Unix() < j.UpdatedUnix || now.Sub(time.Unix(j.UpdatedUnix, 0)) > 30*time.Minute {
		return "", errProof
	}
	if phase != tx.TrialPending && phase != tx.ActivatePending && phase != tx.OpenPending {
		return "", errProof
	}
	if j.Irreversible != (phase != tx.TrialPending) {
		return "", errProof
	}
	return hash(s), nil
}

func genesisVersion(i tx.Identity) bool {
	return i.Sequence == 1 && i.Version == "2.0.0" || i.Sequence == 2 && i.Version == "2.0.2"
}

// Genesis classification must use the actual protected installed genesis identity,
// not merely an allowed genesis version: ordinary seq2/2.0.2 is a normal update.
func classifyGenesis(id, base tx.Identity) (bool, error) {
	if !id.Valid() || !base.Valid() || !genesisVersion(base) || id.Sequence < base.Sequence || id.Sequence == base.Sequence && id != base {
		return false, errProof
	}
	return id == base, nil
}
