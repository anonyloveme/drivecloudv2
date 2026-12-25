package tgclient

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"telecloud/config"
	"telecloud/database"
)

func TestOrdinaryTypedPeerAndExactMessageGuard(t *testing.T) {
	for _, tt := range []struct {
		group  string
		want   ordinaryPeer
		input  tg.InputPeerClass
		actual tg.PeerClass
	}{
		{"-100123", ordinaryPeer{"channel", 123}, &tg.InputPeerChannel{ChannelID: 123}, &tg.PeerChannel{ChannelID: 123}},
		{"-123", ordinaryPeer{"chat", 123}, &tg.InputPeerChat{ChatID: 123}, &tg.PeerChat{ChatID: 123}},
		{"123", ordinaryPeer{"user", 123}, &tg.InputPeerUser{UserID: 123}, &tg.PeerUser{UserID: 123}},
		{"me", ordinaryPeer{"self", 42}, &tg.InputPeerSelf{}, &tg.PeerUser{UserID: 42}},
		{"self", ordinaryPeer{"self", 42}, &tg.InputPeerSelf{}, &tg.PeerUser{UserID: 42}},
	} {
		peer, ok := parseOrdinaryPeer(tt.group, 42)
		if !ok || peer != tt.want || !peer.matchesResolved(tt.input) || !peer.matchesMessage(tt.actual) {
			t.Fatalf("peer mismatched for %s", tt.group)
		}
	}
	for _, bad := range []string{"", "0", "-100", "unknown", "-9223372036854775808"} {
		if _, ok := parseOrdinaryPeer(bad, 42); ok {
			t.Fatal("invalid configured peer accepted")
		}
	}
	p := ordinaryPeer{"channel", 123}
	if p.matchesResolved(&tg.InputPeerChat{ChatID: 123}) || p.matchesMessage(&tg.PeerChat{ChatID: 123}) || p.matchesResolved(&tg.InputPeerChannel{ChannelID: 456}) {
		t.Fatal("peer type/id collision")
	}
	m := &tg.Message{ID: 17, PeerID: &tg.PeerChannel{ChannelID: 123}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 99, Size: 4}}}
	if got, e := exactOrdinaryReadMessage(tg.MessageClassArray{m}, p, 17); e != nil || got != m {
		t.Fatal("valid exact message rejected", e)
	}
	other := *m
	other.PeerID = &tg.PeerChannel{ChannelID: 456}
	wrongID := *m
	wrongID.ID = 18
	wrongType := *m
	wrongType.PeerID = &tg.PeerChat{ChatID: 123}
	for _, msgs := range []tg.MessageClassArray{{&other}, {&wrongID}, {&wrongType}, {m, m}, {m, &tg.MessageEmpty{ID: 17}}, {&tg.MessageService{ID: 17}}, {&tg.MessageEmpty{ID: 17}}} {
		if got, e := exactOrdinaryReadMessage(msgs, p, 17); e == nil || got != nil {
			t.Fatal("incorrect or ambiguous message accepted")
		}
	}
}

func TestOrdinaryCacheScopePeerAccountOwnerAndSizeCollision(t *testing.T) {
	id1, id2 := &storageIdentity{userID: 10}, &storageIdentity{userID: 20}
	c1, c2, c3 := &ordinaryReadConfig{group: "-100123"}, &ordinaryReadConfig{group: "-100456"}, &ordinaryReadConfig{group: "-100123"}
	a := ordinaryScopeKey{c1, id1, ordinaryPeer{"channel", 123}}
	b := ordinaryScopeKey{c2, id1, ordinaryPeer{"channel", 456}}
	otherAccount := ordinaryScopeKey{c3, id2, ordinaryPeer{"channel", 123}}
	now := time.Now()
	value := &cachedLocation{loc: &tg.InputDocumentFileLocation{ID: 11}, api: &tg.Client{}, expiresAt: now.Add(time.Minute)}
	different := &cachedLocation{loc: &tg.InputDocumentFileLocation{ID: 22}, api: &tg.Client{}, expiresAt: now.Add(time.Minute)}
	cache := &ordinaryLocationCache{}
	key := ordinaryLocationKey{a, "alice", 4, 77, 100}
	cache.activate(a)
	if !cache.put(key, value) || cache.get(key, now) != value {
		t.Fatal("verified location not retained")
	}
	for _, changed := range []ordinaryLocationKey{{a, "bob", 4, 77, 100}, {a, "alice", 5, 77, 100}, {a, "alice", 4, 77, 101}, {b, "alice", 4, 77, 100}, {otherAccount, "alice", 4, 77, 100}} {
		if cache.get(changed, now) != nil {
			t.Fatal("cache collision across owner/file/size/peer/account")
		}
	}
	// An old request completing concurrently after group switch must not
	// repopulate the cache, even with an identical message ID.
	ready, done := make(chan struct{}), make(chan bool, 1)
	go func() { <-ready; done <- cache.put(key, value) }()
	cache.activate(b)
	second := ordinaryLocationKey{b, "alice", 4, 77, 100}
	if !cache.put(second, different) {
		t.Fatal("new peer not admitted")
	}
	close(ready)
	if <-done || cache.get(key, now) != nil || cache.get(second, now) != different {
		t.Fatal("late old peer response repopulated cache")
	}
	cache.activate(otherAccount)
	login := ordinaryLocationKey{otherAccount, "alice", 4, 77, 100}
	if cache.get(second, now) != nil || !cache.put(login, value) {
		t.Fatal("account switch failed cache isolation")
	}
	cache.clear()
	if cache.get(login, now) != nil || cache.put(login, different) {
		t.Fatal("logout cache retained previous generation")
	}
	cache.activate(a)
	cache.put(key, value)
	cache.expire(now.Add(2 * time.Minute))
	if cache.get(key, now) != nil {
		t.Fatal("expired location returned")
	}
}

func TestOrdinaryGenerationAndReaderAbortOnGroupSwitchAndLogout(t *testing.T) {
	// These atomics belong only to this synthetic Go test process.
	oldConfig := ordinaryReadConfiguration.Load()
	oldIdentity := mainStorageIdentity.Load()
	oldAuthorized := atomic.LoadInt32(&mainAuthorized)
	oldRunning := atomic.LoadInt32(&mainRunning)
	oldReady := atomic.LoadInt32(&systemReady)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(oldConfig)
		mainStorageIdentity.Store(oldIdentity)
		atomic.StoreInt32(&mainAuthorized, oldAuthorized)
		atomic.StoreInt32(&mainRunning, oldRunning)
		atomic.StoreInt32(&systemReady, oldReady)
		ordinaryLocations.clear()
	})
	generation := &ordinaryReadConfig{group: "-100123"}
	identity := &storageIdentity{userID: 42}
	s := &ordinaryReadScope{key: ordinaryScopeKey{generation, identity, ordinaryPeer{"channel", 123}}, mainAPI: &tg.Client{}}
	s.apis = []*tg.Client{s.mainAPI}
	ordinaryReadConfiguration.Store(generation)
	mainStorageIdentity.Store(identity)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	if !s.still() || !s.contains(s.mainAPI) || s.contains(&tg.Client{}) {
		t.Fatal("valid generation or pinned API incorrect")
	}
	if s.matches(&ordinaryReadConfig{group: generation.group}, identity, true) || s.matches(generation, &storageIdentity{userID: 42}, true) || s.matches(generation, identity, false) {
		t.Fatal("stale same-group reconfiguration or same-account relogin accepted")
	}
	reader := &tgFileReader{ctx: context.Background(), scope: s, size: 3, chunkData: []byte("abc")}
	out := make([]byte, 1)
	if n, e := reader.Read(out); e != nil || n != 1 || !bytes.Equal(out, []byte("a")) {
		t.Fatal("valid buffered read failed", e)
	}
	multi := &multiPartReader{ctx: context.Background(), scope: s, size: 6, parts: []database.FilePart{{FileID: 1, MessageID: 17, Size: 3}, {FileID: 1, MessageID: 18, Size: 3}}, owner: "alice", fileID: 1}
	// This exact existing group setter invalidates before changing the value;
	// it never starts a client or contacts Telegram.
	cfg := &config.Config{LogGroupID: generation.group}
	SetStorageLogGroup(cfg, "-100456")
	if s.still() || cfg.LogGroupID != "-100456" || s.nextAPI() != nil {
		t.Fatal("group switch did not revoke pinned reader")
	}
	if n, e := reader.Read(out); n != 0 || !errors.Is(e, errOrdinaryScopeChanged) {
		t.Fatal("stale buffered bytes returned")
	}
	if n, e := multi.Read(out); n != 0 || !errors.Is(e, errOrdinaryScopeChanged) {
		t.Fatal("multipart rebound after group change")
	}
	if _, e := multi.Seek(3, 0); !errors.Is(e, errOrdinaryScopeChanged) {
		t.Fatal("stale multipart seek allowed")
	}
	// Same-peer bot updates leave the current scope alone. A differing group
	// introduced by any replacement config is revoked even without a restart.
	ordinaryReadConfiguration.Store(generation)
	invalidateChangedReadGroup(&config.Config{LogGroupID: generation.group})
	if !s.still() {
		t.Fatal("same-peer config replacement revoked a valid generation")
	}
	invalidateChangedReadGroup(&config.Config{LogGroupID: "-100456"})
	if s.still() {
		t.Fatal("new peer config replacement kept old generation")
	}
	mainStorageIdentity.Store(nil)
	resetOrdinaryReadConfig(generation.group)
	if s.still() {
		t.Fatal("logged out cached account accepted")
	}
}
