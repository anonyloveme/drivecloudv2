package tgclient

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotd/td/tg"
	"telecloud/vault"
)

func TestVaultForceFileExplicitOpaqueFilename(t *testing.T) {
	const marker = "drivecloud-base64-vault-v1-00000000-0000-4000-8000-000000000001.bin"
	for _, f := range []tg.InputFileClass{&tg.InputFile{ID: 1, Name: marker}, &tg.InputFileBig{ID: 2, Name: marker}} {
		media := vaultUploadedDocument(f, marker)
		if media == nil || !media.ForceFile || media.File != f || media.MimeType != "application/octet-stream" || len(media.Attributes) != 1 {
			t.Fatal("force-file request missing explicit transport metadata")
		}
		name, ok := media.Attributes[0].(*tg.DocumentAttributeFilename)
		if !ok || name.FileName != marker {
			t.Fatal("wrong transport filename")
		}
	}
	for _, f := range []tg.InputFileClass{nil, (*tg.InputFile)(nil), &tg.InputFile{Name: "local.tmp"}, &tg.InputFileBig{Name: "original.txt"}} {
		if vaultUploadedDocument(f, marker) != nil {
			t.Fatal("unexpected local filename allowed")
		}
	}
	if vaultUploadedDocument(&tg.InputFile{Name: "file"}, "file") != nil {
		t.Fatal("invalid marker allowed")
	}
}

func TestVaultKnownFilenameRecoveryStrictGuards(t *testing.T) {
	const marker = "drivecloud-base64-vault-v1-00000000-0000-4000-8000-000000000001.bin"
	p := vault.Part{MessageID: 22, Size: 70}
	b := vaultBoundPeer{identity: &storageIdentity{userID: 42}, peer: &tg.InputPeerChannel{ChannelID: 123}}
	fixture := func() (*tg.Message, *tg.Document) {
		d := &tg.Document{ID: 44, Size: 70, MimeType: "application/octet-stream", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "different-original.txt"}}}
		return &tg.Message{ID: 22, Date: 200, Out: true, FromID: &tg.PeerUser{UserID: 42}, PeerID: &tg.PeerChannel{ChannelID: 123}, Message: marker, Media: &tg.MessageMediaDocument{Document: d}}, d
	}
	m, d := fixture()
	if got, reason := classifyVaultMessage(b, m, 22, marker, 70); got != nil || reason != "filename_mismatch" {
		t.Fatal("strict path weakened")
	}
	if _, ok := verifyVaultDiscovery(b, m, marker, 70, 199); ok {
		t.Fatal("unknown discovery accepted mismatch")
	}
	found, fingerprint, code := classifyRecoveredVaultMessage(b, m, marker, p, 199)
	if found != d || code != "" || !vault.ValidRecoveryFingerprint(fingerprint) || strings.Contains(fingerprint, "different") {
		t.Fatal("verified reference cannot obtain private fingerprint", code)
	}
	known := p
	known.DocumentID = d.ID
	known.RecoveryFingerprint = fingerprint
	if got, fp, code := classifyRecoveredVaultMessage(b, m, marker, known, 0); got != d || fp != fingerprint || code != "" {
		t.Fatal("fingerprint not stable")
	}
	if _, err := getVaultDocument(context.Background(), b, marker, known); !errors.Is(err, vault.ErrIntegrity) {
		t.Fatal("strict doc lookup accepted recovered part")
	}
	if err := (&VaultStorage{}).Delete(context.Background(), "scope", marker, known); !errors.Is(err, vault.ErrDeleteBlocked) {
		t.Fatal("recovered delete attempted")
	}

	for _, tt := range []struct {
		reason vault.DiagnosticCode
		mutate func(*tg.Message, *tg.Document)
	}{
		{"message_id_mismatch", func(m *tg.Message, d *tg.Document) { m.ID = 23 }},
		{"peer_mismatch", func(m *tg.Message, d *tg.Document) { m.PeerID = &tg.PeerChannel{ChannelID: 456} }},
		{"marker_mismatch", func(m *tg.Message, d *tg.Document) { m.Message = "other-marker" }},
		{"recovery_author_mismatch", func(m *tg.Message, d *tg.Document) { m.Out = false }},
		{"recovery_author_mismatch", func(m *tg.Message, d *tg.Document) { m.FromID = &tg.PeerUser{UserID: 43} }},
		{"recovery_author_mismatch", func(m *tg.Message, d *tg.Document) { m.FromID = &tg.PeerChannel{ChannelID: 123} }},
		{"recovery_author_mismatch", func(m *tg.Message, d *tg.Document) { m.FromID = nil }},
		{"recovery_date_mismatch", func(m *tg.Message, d *tg.Document) { m.Date = 198 }},
		{"recovery_date_mismatch", func(m *tg.Message, d *tg.Document) { m.Date = 1700 }},
		{"document_id_invalid", func(m *tg.Message, d *tg.Document) { d.ID = 0 }},
		{"size_mismatch", func(m *tg.Message, d *tg.Document) { d.Size = 71 }},
		{"mime_mismatch", func(m *tg.Message, d *tg.Document) { d.MimeType = "text/plain" }},
		{"recovery_filename_ambiguous", func(m *tg.Message, d *tg.Document) { d.Attributes = nil }},
		{"recovery_filename_ambiguous", func(m *tg.Message, d *tg.Document) {
			d.Attributes = append(d.Attributes, &tg.DocumentAttributeFilename{FileName: "other.txt"})
		}},
		{"recovery_filename_changed", func(m *tg.Message, d *tg.Document) {
			d.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker}}
		}},
	} {
		t.Run(string(tt.reason), func(t *testing.T) {
			m, d := fixture()
			tt.mutate(m, d)
			if got, fp, code := classifyRecoveredVaultMessage(b, m, marker, p, 199); got != nil || fp != "" || code != tt.reason {
				t.Fatalf("wanted %s got %s", tt.reason, code)
			}
		})
	}
	for _, tt := range []struct {
		reason vault.DiagnosticCode
		mutate func(*tg.Message, *tg.Document)
	}{
		{"document_id_mismatch", func(m *tg.Message, d *tg.Document) { d.ID = 45 }},
		{"recovery_filename_changed", func(m *tg.Message, d *tg.Document) { m.Date++ }},
		{"recovery_filename_changed", func(m *tg.Message, d *tg.Document) {
			d.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "other.txt"}}
		}},
		{"recovery_author_mismatch", func(m *tg.Message, d *tg.Document) { m.FromID = &tg.PeerUser{UserID: 44} }},
	} {
		t.Run("fetch/"+string(tt.reason), func(t *testing.T) {
			m, d := fixture()
			tt.mutate(m, d)
			if got, fp, code := classifyRecoveredVaultMessage(b, m, marker, known, 0); got != nil || fp != "" || code != tt.reason {
				t.Fatalf("wanted %s got %s", tt.reason, code)
			}
		})
	}
	for _, bad := range []vault.Part{{Size: 70}, {MessageID: 22, DocumentID: 44, Size: 70}, known} {
		if got, _, code := classifyRecoveredVaultMessage(b, m, marker, bad, 199); got != nil || code != "invalid_reference" {
			t.Fatal("initial recovery accepted unknown or already known doc", code)
		}
	}
	if got, _, code := classifyRecoveredVaultMessage(b, m, marker, p, 0); got != nil || code != "invalid_reference" {
		t.Fatal("fetch accepted unpersisted fingerprint")
	}
}
