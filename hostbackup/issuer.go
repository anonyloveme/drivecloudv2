package hostbackup

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrIssuer = errors.New("operator evidence incomplete")

type Trust struct{ Repository, SignerSHA string }
type ReleaseReceipt struct {
	Repository, SignerSHA, ArtifactSHA string
	Authenticated                      bool
}
type RootObservation struct {
	Target                                                                    Policy
	RootVerified                                                              bool
	ProcessBefore, ProcessAfter                                               string
	VerifiedTLS, VerifiedWriterFence, VerifiedOneSession, NoPublicDuringProof bool
}

func authorizedRoot(t Trust, r ReleaseReceipt, o RootObservation) bool {
	p := o.Target
	return r.Authenticated && t.Repository != "" && strings.TrimSpace(t.Repository) == t.Repository && t.Repository == r.Repository && hexID(t.SignerSHA, 32) && t.SignerSHA == r.SignerSHA && r.ArtifactSHA == p.ArtifactSHA && o.RootVerified && o.ProcessBefore == p.ContainerID && o.ProcessAfter == p.ContainerID && o.VerifiedTLS && o.VerifiedWriterFence && o.VerifiedOneSession && o.NoPublicDuringProof && validTarget(p)
}

// Hash the typed policy BEFORE derived acceptance hash; includes every workload
// and quota/scope identity, not just CID. This binding is unambiguous on restart.
func TargetDigest(p Policy) string {
	if !validTarget(p) {
		return ""
	}
	p.ReportSHA = ""
	x, _ := json.Marshal(p)
	return digest(x)
}

type Charge struct {
	Version                                                        int
	Purpose, Nonce, TargetSHA, ContainerID, ArtifactSHA, ReviewSHA string
	Account, Peer                                                  int64
	PeerKind                                                       string
	MaxDocs                                                        int
	Issued, Expires                                                int64
}

func (c Charge) belongs(p Policy) bool {
	return c.Version == 1 && c.Purpose == "synthetic-encrypted-acceptance" && hexID(c.Nonce, 16) && hexID(c.TargetSHA, 32) && c.TargetSHA == TargetDigest(p) && hexID(c.ReviewSHA, 32) && c.ContainerID == p.ContainerID && c.ArtifactSHA == p.ArtifactSHA && c.Account == p.Account && c.Peer == p.Peer && c.PeerKind == p.PeerKind && c.MaxDocs >= 1 && c.MaxDocs <= 8 && c.Issued > 0 && c.Expires > c.Issued && c.Expires-c.Issued <= 480
}
func (c Charge) live(now time.Time) bool { return c.Issued <= now.Unix() && now.Unix() < c.Expires }
func (c Charge) SHA() string             { x, _ := json.Marshal(c); return digest(x) }

type ProbeTicket struct {
	Target Policy
	Charge Charge
}
type Redemption struct {
	Version                                int
	Nonce, ChargeSHA, TargetSHA, Challenge string
	At                                     int64
}

func (r Redemption) Matches(c Charge, challenge string) bool {
	return r.Version == 1 && hexID(challenge, 16) && r.Challenge == challenge && r.Nonce == c.Nonce && r.ChargeSHA == c.SHA() && r.TargetSHA == c.TargetSHA && r.At >= c.Issued && r.At < c.Expires
}

type RunProof struct {
	Charge                    Charge
	Redeemed                  Redemption
	ActualAccount, ActualPeer int64
	ActualPeerKind            string
	ActualRuntime             RuntimeID
	Started, Finished         int64
}
type RuntimeID struct {
	BinarySHA, BootID     string
	Namespace, StartTicks uint64
}

func (r RuntimeID) matches(p Policy) bool {
	return r.BinarySHA == p.ArtifactSHA && r.BootID == p.BootID && r.Namespace == p.NSInode && r.StartTicks == p.StartTicks
}

type NativeProof struct {
	Transport string       `json:"transport"`
	Source    bool         `json:"source_unchanged"`
	Info      nativeResult `json:"info"`
	Run       RunProof     `json:"run_proof"`
}
type nativeResult struct {
	Status    string `json:"status"`
	Phase     string `json:"phase"`
	Planned   int    `json:"planned_ciphertext_documents"`
	Attempts  int    `json:"ciphertext_send_attempts"`
	Readbacks int    `json:"verified_readback_calls"`
	Parts     int    `json:"parts"`
	DBBytes   int64  `json:"synthetic_database_bytes"`
	Files     int64  `json:"synthetic_metadata_files"`
	RefBytes  int64  `json:"synthetic_referenced_bytes"`
	Restored  bool   `json:"restore_verified"`
	Row       bool   `json:"synthetic_row_matches"`
	Key       bool   `json:"synthetic_master_matches"`
	NoLive    bool   `json:"no_live_apply"`
}

// This pure validator does NOT authorize publication. Linux PublishFirstPromotion
// must obtain spent+redeemed from the root-only ledger, and claim finalization.
func prepareFirstPromotion(t Trust, rel ReleaseReceipt, o RootObservation, spent Charge, redeemed Redemption, raw []byte, now time.Time) (pb, ab []byte, err error) {
	p := o.Target
	var v NativeProof
	if !authorizedRoot(t, rel, o) || !spent.belongs(p) || !redeemed.Matches(spent, redeemed.Challenge) || !decode(raw, &v) || v.Transport != "pinned_existing_main_session_telegram" || !v.Source {
		return nil, nil, ErrIssuer
	}
	q := v.Run
	if q.Charge != spent || q.Redeemed != redeemed || !q.ActualRuntime.matches(p) || q.ActualAccount != p.Account || q.ActualPeerKind != p.PeerKind || q.ActualPeer != p.Peer || q.Started < redeemed.At || q.Finished < q.Started || q.Finished >= spent.Expires || q.Finished > now.Unix() || now.Unix()-q.Finished > 300 {
		return nil, nil, ErrIssuer
	}
	r := v.Info
	if r.Status != "verified_synthetic_roundtrip" || r.Phase != "completed" || r.Planned < 3 || r.Planned > spent.MaxDocs || r.Attempts != r.Planned || r.Parts+1 != r.Planned || r.Readbacks < r.Attempts || r.DBBytes <= 0 || r.DBBytes > 6*(64<<10) || r.Files != 1 || r.RefBytes != 70 || !r.Restored || !r.Row || !r.Key || !r.NoLive {
		return nil, nil, ErrIssuer
	}
	a := Acceptance{Version: 1, ArtifactSHA: p.ArtifactSHA, ContainerID: p.ContainerID, EvidenceSHA: digest(raw), Account: p.Account, Peer: p.Peer, PeerKind: p.PeerKind, Synthetic: true, SingleSession: true, Capped: true, Encrypted: true, Exact: true, Fresh: true, Key: true, Metadata: true, Source: true}
	ab, err = json.Marshal(a)
	if err != nil {
		return nil, nil, ErrIssuer
	}
	p.ReportSHA = digest(ab)
	if !validate(p, a) {
		return nil, nil, ErrIssuer
	}
	pb, err = json.Marshal(p)
	if err != nil {
		return nil, nil, ErrIssuer
	}
	return pb, ab, nil
}
