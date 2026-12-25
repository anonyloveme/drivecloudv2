package tgclient

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"telecloud/vault"
)

func TestVaultDiagnosticExactMetadataRejectsWithoutRawValues(t *testing.T) {
	const marker = "drivecloud-base64-vault-v1-00000000-0000-4000-8000-000000000001.bin"
	b := vaultBoundPeer{identity: &storageIdentity{userID: 42}, peer: &tg.InputPeerChannel{ChannelID: 123}}
	fixture := func() (*tg.Message, *tg.Document) {
		d := &tg.Document{ID: 44, Size: 70, MimeType: "application/octet-stream", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker}}}
		return &tg.Message{ID: 22, PeerID: &tg.PeerChannel{ChannelID: 123}, Message: marker, Media: &tg.MessageMediaDocument{Document: d}}, d
	}
	cases := []struct {
		code   vault.DiagnosticCode
		change func(*tg.Message, *tg.Document)
	}{
		{"message_id_mismatch", func(m *tg.Message, d *tg.Document) { m.ID = 23 }},
		{"peer_mismatch", func(m *tg.Message, d *tg.Document) { m.PeerID = &tg.PeerChannel{ChannelID: 999} }},
		{"marker_mismatch", func(m *tg.Message, d *tg.Document) { m.Message = "private text" }},
		{"media_not_document", func(m *tg.Message, d *tg.Document) { m.Media = &tg.MessageMediaEmpty{} }},
		{"document_missing", func(m *tg.Message, d *tg.Document) {
			m.Media = &tg.MessageMediaDocument{Document: &tg.DocumentEmpty{ID: 44}}
		}},
		{"document_id_invalid", func(m *tg.Message, d *tg.Document) { d.ID = 0 }},
		{"size_mismatch", func(m *tg.Message, d *tg.Document) { d.Size = 69 }},
		{"mime_normalized", func(m *tg.Message, d *tg.Document) { d.MimeType = "APPLICATION/OCTET-STREAM" }},
		{"mime_mismatch", func(m *tg.Message, d *tg.Document) { d.MimeType = "text/plain" }},
		{"filename_missing", func(m *tg.Message, d *tg.Document) { d.Attributes = nil }},
		{"filename_normalized", func(m *tg.Message, d *tg.Document) {
			d.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker + " "}}
		}},
		{"filename_mismatch", func(m *tg.Message, d *tg.Document) {
			d.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "private-name"}}
		}},
	}
	for _, tt := range cases {
		t.Run(string(tt.code), func(t *testing.T) {
			m, d := fixture()
			tt.change(m, d)
			found, reason := classifyVaultMessage(b, m, 22, marker, 70)
			if found != nil || reason != tt.code {
				t.Fatalf("unexpected safe reason %q", reason)
			}
			if _, ok := verifyVaultMessage(b, m, 22, marker, 70); ok {
				t.Fatal("diagnostic must never accept rejected metadata")
			}
		})
	}
	m, d := fixture()
	if got, code := classifyVaultMessage(b, m, 22, marker, 70); got != d || code != "" {
		t.Fatal("valid exact document rejected")
	}
	if got, code := classifyVaultMessage(vaultBoundPeer{}, m, 22, marker, 70); got != nil || code != "scope_unavailable" {
		t.Fatal("unverified identity accepted")
	}
	part := vault.Part{MessageID: 22, DocumentID: 44, Size: 70}
	for _, messages := range []tg.MessagesMessagesClass{&tg.MessagesMessages{Messages: []tg.MessageClass{m}}, &tg.MessagesMessagesSlice{Messages: []tg.MessageClass{m}}, &tg.MessagesChannelMessages{Messages: []tg.MessageClass{m}}} {
		if got, code := classifyVaultResponse(b, messages, marker, part); got != d || code != "" {
			t.Fatal("valid response rejected")
		}
	}
	for _, tt := range []struct {
		messages tg.MessagesMessagesClass
		reason   vault.DiagnosticCode
	}{
		{nil, "rpc_response_type"},
		{&tg.MessagesMessages{}, "message_missing"},
		{&tg.MessagesMessages{Messages: []tg.MessageClass{&tg.MessageEmpty{ID: 22}}}, "message_empty"},
		{&tg.MessagesMessages{Messages: []tg.MessageClass{&tg.MessageService{ID: 22}}}, "message_wrong_type"},
		{&tg.MessagesMessages{Messages: []tg.MessageClass{m, m}}, "message_ambiguous"},
	} {
		if got, code := classifyVaultResponse(b, tt.messages, marker, part); got != nil || code != tt.reason {
			t.Fatalf("response diagnostic %q", code)
		}
	}
	part.DocumentID = 45
	if got, code := classifyVaultResponse(b, &tg.MessagesMessages{Messages: []tg.MessageClass{m}}, marker, part); got != nil || code != "document_id_mismatch" {
		t.Fatal("wrong document ID accepted")
	}
}

func TestVaultDiagnosticRPCAllowlist(t *testing.T) {
	for _, tt := range []struct {
		e       error
		channel bool
		want    vault.DiagnosticCode
	}{
		{context.DeadlineExceeded, true, "rpc_timeout"}, {context.Canceled, false, "rpc_cancelled"},
		{tgerr.New(400, "CHANNEL_INVALID"), true, "rpc_peer_invalid"},
		{tgerr.New(400, "CHANNEL_PRIVATE"), true, "rpc_access_denied"},
		{tgerr.New(400, "MESSAGE_ID_INVALID"), false, "rpc_message_invalid"},
		{tgerr.New(401, "AUTH_KEY_UNREGISTERED"), false, "rpc_auth_unavailable"},
		{tgerr.New(420, "FLOOD_WAIT_10"), true, "rpc_rate_limited"},
		{errors.New("private remote string"), true, "rpc_channel_read_failed"},
		{errors.New("private remote string"), false, "rpc_message_read_failed"},
	} {
		if got := classifyVaultRPC(tt.e, tt.channel); got != tt.want {
			t.Fatalf("got %q, want %q", got, tt.want)
		}
	}
}
