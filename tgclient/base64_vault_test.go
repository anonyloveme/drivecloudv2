package tgclient

import (
	"github.com/gotd/td/tg"
	"testing"
)

func TestVaultVerifiedPeerMarkerAndDocument(t *testing.T) {
	marker := "drivecloud-base64-vault-v1-00000000-0000-4000-8000-000000000001.bin"
	b := vaultBoundPeer{identity: &storageIdentity{userID: 99}, peer: &tg.InputPeerChannel{ChannelID: 123}}
	doc := &tg.Document{ID: 555, Size: 3, MimeType: "application/octet-stream", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker}}}
	msg := &tg.Message{ID: 44, Message: marker, PeerID: &tg.PeerChannel{ChannelID: 123}, Media: &tg.MessageMediaDocument{Document: doc}}
	if d, ok := verifyVaultMessage(b, msg, 44, marker, 3); !ok || d.ID != 555 {
		t.Fatal("valid doc rejected")
	}
	if _, ok := verifyVaultMessage(b, msg, 45, marker, 3); ok {
		t.Fatal("wrong id")
	}
	if _, ok := verifyVaultMessage(b, msg, 44, marker, 4); ok {
		t.Fatal("wrong size")
	}
	msg.PeerID = &tg.PeerChannel{ChannelID: 124}
	if _, ok := verifyVaultMessage(b, msg, 44, marker, 3); ok {
		t.Fatal("wrong peer")
	}
	msg.PeerID = &tg.PeerChannel{ChannelID: 123}
	msg.Message = "different"
	if _, ok := verifyVaultMessage(b, msg, 44, marker, 3); ok {
		t.Fatal("wrong marker")
	}
	msg.Message = marker
	doc.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "ordinary.bin"}}
	if _, ok := verifyVaultMessage(b, msg, 44, marker, 3); ok {
		t.Fatal("wrong filename")
	}
	if peerMatches(&tg.InputPeerSelf{}, &tg.PeerUser{UserID: 100}, 99) {
		t.Fatal("wrong self")
	}
	if !peerMatches(&tg.InputPeerSelf{}, &tg.PeerUser{UserID: 99}, 99) {
		t.Fatal("self mismatch")
	}
}

func TestVaultDiscoveryRequiresOutgoingKnownAuthorAndDate(t *testing.T) {
	marker := "drivecloud-base64-vault-v1-00000000-0000-4000-8000-000000000001.bin"
	b := vaultBoundPeer{identity: &storageIdentity{userID: 99}, peer: &tg.InputPeerChannel{ChannelID: 123}}
	doc := &tg.Document{ID: 555, Size: 3, MimeType: "application/octet-stream", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker}}}
	m := &tg.Message{ID: 44, Date: 200, Out: true, Message: marker, PeerID: &tg.PeerChannel{ChannelID: 123}, FromID: &tg.PeerUser{UserID: 99}, Media: &tg.MessageMediaDocument{Document: doc}}
	if _, ok := verifyVaultDiscovery(b, m, marker, 3, 199); !ok {
		t.Fatal("exact own marker rejected")
	}
	m.Out = false
	if _, ok := verifyVaultDiscovery(b, m, marker, 3, 199); ok {
		t.Fatal("other member copied marker")
	}
	m.Out = true
	m.FromID = &tg.PeerUser{UserID: 88}
	if _, ok := verifyVaultDiscovery(b, m, marker, 3, 199); ok {
		t.Fatal("other author accepted")
	}
	m.FromID = &tg.PeerChannel{ChannelID: 123}
	if _, ok := verifyVaultDiscovery(b, m, marker, 3, 199); ok {
		t.Fatal("anonymous author accepted")
	}
	m.FromID = &tg.PeerUser{UserID: 99}
	m.Date = 100
	if _, ok := verifyVaultDiscovery(b, m, marker, 3, 199); ok {
		t.Fatal("preexisting marker accepted")
	}
}
