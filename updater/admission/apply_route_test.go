package admission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	b "telecloud/updatebridge"
	tx "telecloud/updater/transaction"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestApplyRouteReceiptBeforeDispatchAndNoSecretPersistence(t *testing.T) {
	old, next := identity(1), identity(2)
	now := time.Now()
	session := strings.Repeat("s", 40)
	pass := "fixture-only-password"
	hash, _ := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	handle := strings.Repeat("a", 64)
	actor, credential := sum([]byte("fixture-admin")), sum(hash)
	var used atomic.Bool
	var stageCalls atomic.Int64
	var need atomic.Bool
	need.Store(true)
	store := &memStore{v: tx.State{Format: 1, Revision: 1, Installed: old, Highest: old}}
	s := &Service{readyFor: func(context.Context, tx.Identity, tx.Identity) error { return nil },
		requireApplyRoute: func(context.Context, tx.Identity, tx.Identity) (bool, error) { return need.Load(), nil },
		routeOrigin:       "https://fixture.example",
		actor:             actor, credential: credential,
		current: func(context.Context) (tx.Identity, error) { return old, nil },
		rate:    &memRate{}, catalog: &testCatalog{r: Release{Identity: next, Notes: []string{}, Expires: now.Add(time.Hour).Unix()}},
		observe: func(_ context.Context, i tx.Identity, tok string, reauth bool) (Binding, error) {
			if i != old || tok != session {
				return Binding{}, errDenied
			}
			v := Binding{ActorSHA: actor, CredentialSHA: credential, Expires: now.Add(time.Hour).Unix()}
			if reauth {
				v.Verifier = bytes.Clone(hash)
			}
			return v, nil
		}}
	stage := make(chan struct{})
	end := make(chan struct{})
	defer close(end)
	drv := receiptStageDriver{run: func() {
		stageCalls.Add(1)
		// Stage only runs after acceptance and preparing were durably saved;
		// this synthetic store mirrors the root journal and is read under lock.
		obs, e := store.Load()
		if e != nil || obs.Job == nil || obs.Job.Phase != tx.Preparing || obs.Job.ApplyReceipt == nil || !obs.Job.ApplyReceipt.ValidFor(*obs.Job) {
			t.Error("missing receipt before dispatch")
		}
		close(stage)
		<-end
	}}
	engine, e := tx.New(store, s, drv)
	if e != nil {
		t.Fatal(e)
	}
	s.Engine = engine
	sel := next.Selection()
	cand := &b.Selection{ReleaseID: sel.ReleaseID, ManifestSHA256: sel.ManifestSHA256, ArtifactSHA256: sel.ArtifactSHA256}
	rq := func(ingress string) b.Request {
		return b.Request{Protocol: b.Version, Command: "apply", Session: session, Selection: cand, Password: []byte(pass), IngressTicket: ingress}
	}
	// Current serving system has no trusted ingress verifier. Missing and
	// fabricated handles both reject before accepting or even entering Stage.
	for _, input := range []string{"", handle} {
		if r := s.Handle(context.Background(), rq(input)); r.Error == "" {
			t.Fatal("required route accepted without verifier")
		}
	}
	if z, _ := store.Load(); z.Job != nil || z.Revision != 1 || stageCalls.Load() != 0 {
		t.Fatal("effect on denied admission")
	}
	s.verifyApplyRoute = func(ctx context.Context, h, sessionSHA string, o, n tx.Identity) (tx.RouteEvidence, error) {
		if h != handle || sessionSHA != sum([]byte(session)) || o != old || n != next || !used.CompareAndSwap(false, true) {
			return tx.RouteEvidence{}, errors.New("synthetic one-time denial")
		}
		return tx.RouteEvidence{Kind: "enrolled_connector_https_v1", Origin: "https://fixture.example", ProofSHA: strings.Repeat("9", 64), IssuedUnix: now.Unix(), ExpiresUnix: now.Add(110 * time.Second).Unix()}, nil
	}
	// This is a synthetic authority only; not a claim of actual TLS.
	res := s.Handle(context.Background(), rq(handle))
	if res.Error != "" || res.View == nil || res.View.Transaction == nil {
		t.Fatalf("fixture Apply denied: %s", res.Error)
	}
	select {
	case <-stage:
	case <-time.After(time.Second):
		t.Fatal("Stage did not run")
	}
	got, e := store.Load()
	if e != nil || got.Job == nil || got.Job.ApplyReceipt == nil {
		t.Fatal("receipt absent")
	}
	receipt := got.Job.ApplyReceipt
	if receipt.Job != res.View.Transaction.ID || receipt.ActorSHA != actor || receipt.CredentialSHA != credential || receipt.Old != old || receipt.Next != next || !receipt.ValidFor(*got.Job) {
		t.Fatal("wrong receipt binding")
	}
	raw, _ := json.Marshal(got)
	for _, v := range []string{session, pass, string(hash), handle, sum([]byte(session))} {
		if strings.Contains(string(raw), v) {
			t.Fatal("secret or ticket leaked into journal")
		}
	}
	if raw, _ := json.Marshal(res); strings.Contains(string(raw), receipt.ReceiptSHA) {
		t.Fatal("private receipt exposed to browser")
	}
	if r := s.Handle(context.Background(), rq(handle)); r.Error != "update_busy" {
		t.Fatal("duplicate Apply accepted")
	}
}

type receiptStageDriver struct {
	tx.Driver
	run func()
}

func (d receiptStageDriver) Stage(context.Context, string, tx.Identity, tx.Identity) error {
	d.run()
	return errors.New("synthetic stop before mutation")
}

func TestApplyRouteMissingVerifierAndWrongProof(t *testing.T) {
	ctx := context.Background()
	old, next := identity(1), identity(2)
	session, handle := strings.Repeat("s", 40), strings.Repeat("a", 64)
	need := true
	s := &Service{routeOrigin: "https://fixture.example", requireApplyRoute: func(context.Context, tx.Identity, tx.Identity) (bool, error) { return need, nil }}
	if _, _, e := s.routeFor(ctx, "", session, old, next); e == nil {
		t.Fatal("required route absent")
	}
	need = false
	if v, _, e := s.routeFor(ctx, "", session, old, next); e != nil || v != (tx.RouteEvidence{}) {
		t.Fatal("unqualified update blocked")
	}
	if _, _, e := s.routeFor(ctx, handle, session, old, next); e == nil {
		t.Fatal("caller ticket considered proof")
	}
	for _, kind := range []string{"header_only", "wrong_origin", "expired", "cancelled"} {
		s.verifyApplyRoute = func(context.Context, string, string, tx.Identity, tx.Identity) (tx.RouteEvidence, error) {
			now := time.Now().Unix()
			v := tx.RouteEvidence{Kind: "direct_tls_https_v1", Origin: s.routeOrigin, ProofSHA: strings.Repeat("b", 64), IssuedUnix: now - 1, ExpiresUnix: now + 30}
			switch kind {
			case "header_only":
				v.Kind = kind
			case "wrong_origin":
				v.Origin = "https://other.example"
			case "expired":
				v.ExpiresUnix = now
			case "cancelled":
				return v, context.Canceled
			}
			return v, nil
		}
		if _, _, e := s.routeFor(ctx, handle, session, old, next); e == nil {
			t.Fatalf("accepted %s", kind)
		}
	}
	s.requireApplyRoute = nil
	if _, _, e := s.routeFor(ctx, "", session, old, next); e == nil {
		t.Fatal("nil required policy permitted")
	}
}

func TestApplyRoutePolicyRecheckedBeforeAcceptance(t *testing.T) {
	ctx := context.Background()
	old, next := identity(1), identity(2)
	need := false
	now := time.Now().Unix()
	session, approval := strings.Repeat("s", 40), strings.Repeat("t", 64)
	s := &Service{requireApplyRoute: func(context.Context, tx.Identity, tx.Identity) (bool, error) { return need, nil }}
	g := grant{ticketSHA: sum([]byte(approval)), sessionSHA: sum([]byte(session)), old: old, next: next, actor: strings.Repeat("b", 64), credential: strings.Repeat("c", 64), expiry: now + 200}
	s.active = g
	j := tx.Job{ID: "1234567890abcdef0123456789abcdef", Old: old, Next: next, Phase: tx.Accepted, UpdatedUnix: now}
	c := tx.Credentials{SessionProof: session, Approval: approval}
	// Qualification changed after earlier Resolve: no receipt, no admission.
	need = true
	if _, e := s.ApplyReceiptFor(ctx, c, j); e == nil || s.active.receipted {
		t.Fatal("route requirement bypassed after Resolve")
	}
	need = false
	s.active.required = true
	if _, e := s.ApplyReceiptFor(ctx, c, j); e == nil || s.active.receipted {
		t.Fatal("required admission downgraded")
	}
	s.active = g
	if r, e := s.ApplyReceiptFor(ctx, c, j); e != nil || r != nil || !s.active.receipted {
		t.Fatal("explicit unqualified rejected")
	}
	if _, e := s.ApplyReceiptFor(ctx, c, j); e == nil {
		t.Fatal("active grant reused")
	}
}
