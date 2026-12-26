package tgclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"io"
	"net/http/httptest"
	"strings"
	"telecloud/database"
	"testing"
)

func TestOrdinaryReadDiagnosticFixedEnums(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"CHANNEL_INVALID", "rpc_peer_invalid"},
		{"CHANNEL_PRIVATE", "rpc_access_denied"},
		{"CHAT_ADMIN_REQUIRED", "rpc_access_denied"},
		{"USER_NOT_PARTICIPANT", "rpc_access_denied"},
		{"MESSAGE_ID_INVALID", "rpc_message_invalid"},
		{"AUTH_KEY_UNREGISTERED", "rpc_auth_unavailable"},
		{"FLOOD_WAIT_99", "rpc_rate_limited"},
		{"FILE_REFERENCE_EXPIRED", "rpc_file_reference"},
		{"FILE_MIGRATE_4", "rpc_file_migrate"},
		{"LOCATION_INVALID", "rpc_file_location"},
		{"OFFSET_INVALID", "rpc_range"},
		{"TIMEOUT", "rpc_timeout"},
		{"secret_private_value_87", "rpc_other"},
	} {
		e := ordinaryRPCFailure("fetch", tgerr.New(400, tc.raw))
		want := "fetch/" + tc.want
		if MediaReadDiagnostic(fmt.Errorf("wrapper: %w", e)) != want || e.Error() != want {
			t.Fatalf("unexpected diagnostic for synthetic category: %s", want)
		}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{ordinaryRPCFailure("message_rpc", context.Canceled), "message_rpc/rpc_cancelled"},
		{ordinaryRPCFailure("peer", context.DeadlineExceeded), "peer/rpc_timeout"},
		{ordinaryFailure("scope", "configuration_missing", errOrdinaryScopeChanged), "scope/configuration_missing"},
		{ordinaryFailure("private_raw_stage", "private_raw_reason", errors.New("secret")), "stream/unknown"},
		{errors.New("secret raw token"), "stream/unknown"},
		{io.ErrUnexpectedEOF, "stream/unexpected_eof"},
	} {
		if got := MediaReadDiagnostic(tc.err); got != tc.want || strings.Contains(got, "secret") {
			t.Fatalf("diagnostic leaked/mismatched: %s", got)
		}
	}
	if !errors.Is(ordinaryFailure("scope", "identity_invalid", errOrdinaryScopeChanged), errOrdinaryScopeChanged) {
		t.Fatal("scope-change sentinel lost")
	}
}

func TestOrdinaryReadDiagnosticExactMessageDenial(t *testing.T) {
	p := ordinaryPeer{"channel", 123}
	m := &tg.Message{ID: 17, PeerID: &tg.PeerChannel{ChannelID: 123}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 9, Size: 4}}}
	other := *m
	other.PeerID = &tg.PeerChannel{ChannelID: 456}
	noMedia := *m
	noMedia.Media = nil
	for _, tc := range []struct {
		name        string
		msgs        tg.MessageClassArray
		want        string
		legacyRetry bool
	}{
		{"missing", nil, "message/absent", true},
		{"empty", tg.MessageClassArray{&tg.MessageEmpty{ID: 17}}, "message/empty", false},
		{"empty peer mismatch", tg.MessageClassArray{&tg.MessageEmpty{ID: 17, PeerID: &tg.PeerChannel{ChannelID: 456}}}, "message/peer_mismatch", false},
		{"service", tg.MessageClassArray{&tg.MessageService{ID: 17}}, "message/service", false},
		{"duplicate", tg.MessageClassArray{m, &tg.MessageEmpty{ID: 17}}, "message/ambiguous", false},
		{"wrong peer", tg.MessageClassArray{&other}, "message/peer_mismatch", false},
		{"no media", tg.MessageClassArray{&noMedia}, "message/no_media", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, e := exactOrdinaryReadMessage(tc.msgs, p, 17)
			if got != nil || e == nil || MediaReadDiagnostic(e) != tc.want || legacyOrdinaryReadFallback(e) != tc.legacyRetry {
				t.Fatalf("denial or diagnostic changed: %v", MediaReadDiagnostic(e))
			}
		})
	}
	if got, e := exactOrdinaryReadMessage(tg.MessageClassArray{m}, p, 17); got != m || e != nil {
		t.Fatal("valid exact message rejected")
	}
}

type syntheticFailedMediaReader struct {
	*bytes.Reader
	e error
}

func (r *syntheticFailedMediaReader) Read([]byte) (int, error) { return 0, r.e }

func TestOrdinaryDiagnosticFirstReadRetainsCauseNoBody(t *testing.T) {
	w := httptest.NewRecorder()
	q := httptest.NewRequest("GET", "/synthetic", nil)
	q.Header.Set("Range", "bytes=0-2")
	cause := ordinaryRPCFailure("fetch", tgerr.New(400, "FILE_REFERENCE_EXPIRED"))
	f := database.File{Filename: "synthetic.jpg", Size: 4}
	e := serveOpenedTelegramFile(q, w, f, &syntheticFailedMediaReader{bytes.NewReader([]byte("ABCD")), cause})
	if MediaReadDiagnostic(e) != "fetch/rpc_file_reference" || w.Body.Len() != 0 || w.Header().Get("Content-Range") != "" || w.Header().Get("Content-Length") != "" {
		t.Fatal("false success or lost diagnostic")
	}
}

func TestOrdinaryUntypedReaderErrorNeverLeaksRawText(t *testing.T) {
	cause := errors.New("private storage detail")
	e := boundedOrdinaryReadError(cause)
	if e.Error() != "stream/unknown" || MediaReadDiagnostic(e) != "stream/unknown" || !errors.Is(e, cause) {
		t.Fatal("untyped reader error not sanitized or cause lost")
	}
	w, q := httptest.NewRecorder(), httptest.NewRequest("GET", "/synthetic", nil)
	e = serveOpenedTelegramFile(q, w, database.File{Filename: "synthetic.jpg", Size: 4}, &syntheticFailedMediaReader{bytes.NewReader([]byte("ABCD")), cause})
	if e == nil || strings.Contains(e.Error(), "private storage detail") || MediaReadDiagnostic(e) != "stream/unknown" || w.Body.Len() != 0 {
		t.Fatal("raw error leaked from media reader")
	}
}
