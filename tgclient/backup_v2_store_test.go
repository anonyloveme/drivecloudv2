package tgclient

import (
	"bytes"
	"context"
	"strings"
	"sync/atomic"
	"telecloud/backupv2"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

func syntheticBackupMarker() string {
	return "drivecloud-backup-v2-" + strings.Repeat("ab", 16) + "-manifest"
}
func syntheticBackupMessage(marker string) *tg.Message {
	return &tg.Message{
		ID: 11, Out: true, Date: 100, Message: marker,
		PeerID: &tg.PeerChannel{ChannelID: 20}, FromID: &tg.PeerUser{UserID: 5},
		Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 30, Size: 100, MimeType: "application/octet-stream", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker + ".bin"}}}},
	}
}
func TestBackupDocumentStrictAuthScopeAndOpaqueMarker(t *testing.T) {
	marker := syntheticBackupMarker()
	peer := ordinaryPeer{"channel", 20}
	if _, e := verifyBackupDocument(peer, 5, syntheticBackupMessage(marker), 11, 30, marker, 100, 95, 105); e != nil {
		t.Fatal(e)
	}
	cases := map[string]func(*tg.Message){
		"wrong peer":         func(m *tg.Message) { m.PeerID = &tg.PeerChat{ChatID: 20} },
		"same type wrong id": func(m *tg.Message) { m.PeerID = &tg.PeerChannel{ChannelID: 21} },
		"wrong author":       func(m *tg.Message) { m.FromID = &tg.PeerUser{UserID: 6} },
		"anonymous":          func(m *tg.Message) { m.FromID = &tg.PeerChannel{ChannelID: 20} },
		"no author":          func(m *tg.Message) { m.FromID = nil },
		"incoming":           func(m *tg.Message) { m.Out = false },
		"old":                func(m *tg.Message) { m.Date = 94 },
		"future":             func(m *tg.Message) { m.Date = 106 },
		"wrong marker":       func(m *tg.Message) { m.Message += "x" },
		"wrong message":      func(m *tg.Message) { m.ID++ },
		"wrong document":     func(m *tg.Message) { m.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).ID++ },
		"wrong size":         func(m *tg.Message) { m.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).Size++ },
		"wrong mime":         func(m *tg.Message) { m.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).MimeType = "image/png" },
		"wrong filename": func(m *tg.Message) {
			m.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).Attributes[0] = &tg.DocumentAttributeFilename{FileName: "wrong.bin"}
		},
		"duplicate attr": func(m *tg.Message) {
			d := m.Media.(*tg.MessageMediaDocument).Document.(*tg.Document)
			d.Attributes = append(d.Attributes, d.Attributes[0])
		},
		"forwarded": func(m *tg.Message) { m.SetFwdFrom(tg.MessageFwdHeader{Date: 99}) },
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			m := syntheticBackupMessage(marker)
			alter(m)
			if _, e := verifyBackupDocument(peer, 5, m, 11, 30, marker, 100, 95, 105); e == nil {
				t.Fatal("invalid document accepted")
			}
		})
	}
	self := syntheticBackupMessage(marker)
	self.PeerID = &tg.PeerUser{UserID: 5}
	self.FromID = nil
	if _, e := verifyBackupDocument(ordinaryPeer{"self", 5}, 5, self, 11, 30, marker, 100, 95, 105); e != nil {
		t.Fatal("self exact outgoing rejected")
	}
}
func TestBackupResponseExactSingleMessageAndBoundedWriter(t *testing.T) {
	marker := syntheticBackupMarker()
	peer := ordinaryPeer{"channel", 20}
	r := backupv2.Ref{MessageID: 11, DocumentID: 30}
	m := syntheticBackupMessage(marker)
	for _, entries := range []tg.MessageClassArray{
		{m, m}, {m, &tg.MessageEmpty{ID: 11}}, {&tg.MessageEmpty{ID: 11}},
	} {
		if _, e := verifyBackupResponse(peer, 5, &tg.MessagesMessages{Messages: entries}, r, marker, 100, 95, 105); e == nil {
			t.Fatal("ambiguous response accepted")
		}
	}
	if _, e := verifyBackupResponse(peer, 5, &tg.MessagesMessages{Messages: []tg.MessageClass{m}}, r, marker, 100, 95, 105); e != nil {
		t.Fatal(e)
	}
	w := backupBoundedWriter{max: 64}
	if n, e := w.Write(bytes.Repeat([]byte{1}, 50)); e != nil || n != 50 {
		t.Fatal("valid data rejected")
	}
	if n, e := w.Write(bytes.Repeat([]byte{1}, 15)); e == nil || n != 0 || w.buf.Len() != 50 {
		t.Fatal("oversize escaped bound")
	}
}
func TestBackupPinnedGenerationRejectsSamePeerAfterSwitch(t *testing.T) {
	oldCfg := ordinaryReadConfiguration.Load()
	oldID := mainStorageIdentity.Load()
	oldA := atomic.LoadInt32(&mainAuthorized)
	oldR := atomic.LoadInt32(&mainRunning)
	oldReady := atomic.LoadInt32(&systemReady)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(oldCfg)
		mainStorageIdentity.Store(oldID)
		atomic.StoreInt32(&mainAuthorized, oldA)
		atomic.StoreInt32(&mainRunning, oldR)
		atomic.StoreInt32(&systemReady, oldReady)
	})
	gen := &ordinaryReadConfig{group: "-10020"}
	id := &storageIdentity{userID: 5}
	ordinaryReadConfiguration.Store(gen)
	mainStorageIdentity.Store(id)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	p := &ordinaryReadScope{key: ordinaryScopeKey{config: gen, identity: id, peer: ordinaryPeer{"channel", 20}}}
	scope := backupv2.Scope{OwnerID: strings.Repeat("ab", 16), AccountID: 5, PeerKind: "channel", PeerID: 20}
	st := &BackupTelegramStore{pinned: p, peer: &tg.InputPeerChannel{ChannelID: 20}, scope: scope}
	if got, e := st.CurrentScope(context.Background()); e != nil || got != scope {
		t.Fatal("correct pinned scope rejected")
	}
	ordinaryReadConfiguration.Store(&ordinaryReadConfig{group: "-10020"})
	if _, e := st.CurrentScope(context.Background()); e == nil {
		t.Fatal("generation switch accepted")
	}
	ordinaryReadConfiguration.Store(gen)
	mainStorageIdentity.Store(&storageIdentity{userID: 5})
	if _, e := st.CurrentScope(context.Background()); e == nil {
		t.Fatal("same-account new session accepted")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, e := st.CurrentScope(ctx); e == nil {
		t.Fatal("expired context accepted")
	}
}
