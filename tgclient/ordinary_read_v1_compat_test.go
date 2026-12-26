package tgclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"io"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"telecloud/database"
	"testing"
	"time"
)

func TestOrdinaryV1FallbackNarrowTypedOnly(t *testing.T) {
	bot, main := &tg.Client{}, &tg.Client{}
	loc := &tg.InputDocumentFileLocation{ID: 99}
	for _, tc := range []struct {
		name  string
		first error
		retry bool
	}{
		{"absent", ordinaryFailure("message", "absent", nil), true},
		{"empty", ordinaryFailure("message", "empty", nil), true},
		{"no media", ordinaryFailure("message", "no_media", nil), true},
		{"access", ordinaryRPCFailure("message_rpc", tgerr.New(400, "CHANNEL_PRIVATE")), true},
		{"message invalid", ordinaryRPCFailure("message_rpc", tgerr.New(400, "MESSAGE_ID_INVALID")), true},
		{"peer denied", ordinaryRPCFailure("peer", tgerr.New(400, "CHAT_ADMIN_REQUIRED")), true},
		{"pinned bot no longer eligible", ordinaryFailure("peer", "client_unavailable", nil), true},
		{"wrong peer", ordinaryFailure("message", "peer_mismatch", nil), false},
		{"empty wrong peer", ordinaryFailure("peer", "peer_mismatch", nil), false},
		{"duplicate", ordinaryFailure("message", "ambiguous", nil), false},
		{"service", ordinaryFailure("message", "service", nil), false},
		{"wrong doc size", ordinaryFailure("document", "size_mismatch", nil), false},
		{"wrong photo size", ordinaryFailure("photo", "size_mismatch", nil), false},
		{"auth lost", ordinaryRPCFailure("message_rpc", tgerr.New(401, "AUTH_KEY_UNREGISTERED")), false},
		{"raw spoof", errors.New("message not found no media"), false},
		{"scope changed", errOrdinaryScopeChanged, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			a, l, e := resolveOrdinaryWithMain(context.Background(), bot, main, func() bool { return true }, func(p *tg.Client) (tg.InputFileLocationClass, error) {
				calls++
				if p == bot {
					return nil, tc.first
				}
				if p != main {
					t.Fatal("unbound client")
				}
				return loc, nil
			})
			if tc.retry {
				if e != nil || a != main || l != loc || calls != 2 {
					t.Fatal("main fallback not exact")
				}
			} else if e == nil || a != nil || l != nil || calls != 1 {
				t.Fatal("inadmissible fallback")
			}
		})
	}
	for _, invalidateAfter := range []int{1, 2} {
		calls := 0
		a, l, e := resolveOrdinaryWithMain(context.Background(), bot, main, func() bool { return calls < invalidateAfter }, func(p *tg.Client) (tg.InputFileLocationClass, error) {
			calls++
			if p == bot {
				return nil, ordinaryFailure("message", "empty", nil)
			}
			return loc, nil
		})
		if a != nil || l != nil || !errors.Is(e, errOrdinaryScopeChanged) || calls != invalidateAfter {
			t.Fatal("generation switch admitted bytes")
		}
	}
	a, l, e := resolveOrdinaryWithMain(context.Background(), bot, main, func() bool { return true }, func(p *tg.Client) (tg.InputFileLocationClass, error) {
		if p == bot {
			return nil, ordinaryFailure("message", "empty", nil)
		}
		return nil, ordinaryFailure("document", "size_mismatch", nil)
	})
	if a != nil || l != nil || MediaReadDiagnostic(e) != "main_fallback/document/size_mismatch" {
		t.Fatal("wrong main result admitted or diagnostic lost")
	}
	calls := 0
	_, _, e = resolveOrdinaryWithMain(context.Background(), main, main, func() bool { return true }, func(*tg.Client) (tg.InputFileLocationClass, error) {
		calls++
		return nil, ordinaryFailure("message", "empty", nil)
	})
	if e == nil || calls != 1 {
		t.Fatal("main retried itself")
	}
}

func TestOrdinaryDocumentExactSizeAndLegacyV1PhotoRendition(t *testing.T) {
	doc := &tg.Message{Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 99, Size: 2175}}}
	if l, e := ordinaryMediaLocation(doc, 2175); e != nil || l.(*tg.InputDocumentFileLocation).ID != 99 {
		t.Fatal("matching original rejected")
	}
	if l, e := ordinaryMediaLocation(doc, 2174); l != nil || MediaReadDiagnostic(e) != "document/size_mismatch" {
		t.Fatal("wrong document size accepted")
	}
	p := &tg.Photo{ID: 22, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "m", W: 40, H: 30, Size: 2175},
		&tg.PhotoSize{Type: "x", W: 160, H: 90, Size: 3000},
	}}
	m := &tg.Message{Media: &tg.MessageMediaPhoto{Photo: p}}
	// Exact V1 legacy policy: largest available rendition, even when the
	// DB's old original size metadata differs. Do not silently introduce
	// a new refusal or claim the rendition is cryptographically original.
	if l, e := ordinaryMediaLocation(m, 2175); e != nil || l.(*tg.InputPhotoFileLocation).ThumbSize != "x" {
		t.Fatal("legacy V1 photo rendition selection changed")
	}
	p.Sizes = nil
	if l, e := ordinaryMediaLocation(m, 2175); l != nil || MediaReadDiagnostic(e) != "photo/missing_size" {
		t.Fatal("missing legacy size accepted")
	}
}

type ordinaryFixtureRPC struct {
	t                 *testing.T
	bot               bool
	raw               []byte
	messages, fetches int
}

func (f *ordinaryFixtureRPC) Invoke(_ context.Context, input bin.Encoder, out bin.Decoder) error {
	switch r := input.(type) {
	case *tg.ChannelsGetChannelsRequest:
		if len(r.ID) != 1 || r.ID[0].(*tg.InputChannel).ChannelID != 123 {
			f.t.Fatal("unexpected configured peer")
		}
		out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: 123, AccessHash: 456}}}
	case *tg.ChannelsGetMessagesRequest:
		f.messages++
		ch, ok := r.Channel.(*tg.InputChannel)
		if !ok || ch.ChannelID != 123 || ch.AccessHash != 456 || len(r.ID) != 1 || r.ID[0].(*tg.InputMessageID).ID != 17 {
			f.t.Fatal("peer/message changed")
		}
		var m tg.MessageClass = &tg.MessageEmpty{ID: 17}
		if !f.bot {
			m = &tg.Message{ID: 17, PeerID: &tg.PeerChannel{ChannelID: 123}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 99, AccessHash: 77, FileReference: []byte{3, 4, 5}, Size: int64(len(f.raw))}}}
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{m}}
	case *tg.UploadGetFileRequest:
		f.fetches++
		if f.bot {
			f.t.Fatal("attempted bytes from inaccessible bot")
		}
		loc, ok := r.Location.(*tg.InputDocumentFileLocation)
		if !ok || loc.ID != 99 || loc.AccessHash != 77 || !bytes.Equal(loc.FileReference, []byte{3, 4, 5}) || r.Offset != 0 || r.Limit != 1048576 || !r.Precise {
			f.t.Fatal("fetch reference/range mismatch")
		}
		out.(*tg.UploadFileBox).File = &tg.UploadFile{Bytes: append([]byte(nil), f.raw...)}
	default:
		f.t.Fatal("unexpected synthetic RPC")
	}
	return nil
}

func TestOrdinaryV1CompatExactSyntheticJPEGRoundtripAndRange(t *testing.T) {
	raw, e := os.ReadFile("testdata/media-read-qa-photo.jpg")
	if e != nil {
		t.Fatal(e)
	}
	want := "49c12ff06fb5709b8d1c6c7e87b5940529b8962ab5da3ba2fb8cd766101cfe6b"
	hash := sha256.Sum256(raw)
	if len(raw) != 2175 || hex.EncodeToString(hash[:]) != want {
		t.Fatal("fixture bytes not exact")
	}
	br, mr := &ordinaryFixtureRPC{t: t, bot: true, raw: raw}, &ordinaryFixtureRPC{t: t, raw: raw}
	bot, main := tg.NewClient(br), tg.NewClient(mr)
	oldConfig := ordinaryReadConfiguration.Load()
	oldIdentity := mainStorageIdentity.Load()
	oldAuthorized, oldRunning, oldReady := atomic.LoadInt32(&mainAuthorized), atomic.LoadInt32(&mainRunning), atomic.LoadInt32(&systemReady)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(oldConfig)
		mainStorageIdentity.Store(oldIdentity)
		atomic.StoreInt32(&mainAuthorized, oldAuthorized)
		atomic.StoreInt32(&mainRunning, oldRunning)
		atomic.StoreInt32(&systemReady, oldReady)
		ordinaryLocations.clear()
	})
	gen, id := &ordinaryReadConfig{group: "-100123"}, &storageIdentity{userID: 42}
	ordinaryReadConfiguration.Store(gen)
	mainStorageIdentity.Store(id)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	scope := &ordinaryReadScope{key: ordinaryScopeKey{gen, id, ordinaryPeer{"channel", 123}}, mainAPI: main, apis: []*tg.Client{bot}, active: func() []*tg.Client { return []*tg.Client{bot} }}
	ordinaryLocations.activate(scope.key)
	f := database.File{Filename: "synthetic.jpg", Size: int64(len(raw))}
	serve := func(rangeHeader string) *httptest.ResponseRecorder {
		r, e := getSinglePartReader(context.Background(), 17, int64(len(raw)), scope, 5, "qa_owner")
		if e != nil {
			t.Fatal(MediaReadDiagnostic(e))
		}
		defer r.Close()
		w, q := httptest.NewRecorder(), httptest.NewRequest("GET", "/synthetic", nil)
		if rangeHeader != "" {
			q.Header.Set("Range", rangeHeader)
		}
		if e := serveOpenedTelegramFile(q, w, f, r); e != nil {
			t.Fatal(MediaReadDiagnostic(e))
		}
		return w
	}
	w := serve("")
	got := sha256.Sum256(w.Body.Bytes())
	if w.Code != 200 || hex.EncodeToString(got[:]) != want {
		t.Fatal("original roundtrip byte mismatch")
	}
	w = serve("bytes=111-119")
	if w.Code != 206 || w.Header().Get("Content-Range") != "bytes 111-119/2175" || !bytes.Equal(w.Body.Bytes(), raw[111:120]) {
		t.Fatal("range failed")
	}
	if br.messages != 1 || br.fetches != 0 || mr.messages != 1 || mr.fetches != 2 {
		t.Fatal("unexpected resolver/cache/fetch sequence")
	}
}

func TestOrdinaryMalformedResponseDeniedWithoutFallback(t *testing.T) {
	for _, r := range []tg.MessagesMessagesClass{nil, (*tg.MessagesMessages)(nil), (*tg.MessagesMessagesSlice)(nil), (*tg.MessagesChannelMessages)(nil)} {
		msgs, e := ordinaryResponseMessages(r)
		if msgs != nil || MediaReadDiagnostic(e) != "message_rpc/unexpected_response" || ordinaryMayRetryMain(e) {
			t.Fatal("malformed response could invoke fallback")
		}
	}
	if msgs, e := ordinaryResponseMessages(&tg.MessagesMessages{}); e != nil || len(msgs) != 0 {
		t.Fatal("legitimate empty container rejected")
	}
	peer := ordinaryPeer{"channel", 123}
	for _, m := range []tg.MessageClass{nil, (*tg.Message)(nil), (*tg.MessageEmpty)(nil), (*tg.MessageService)(nil)} {
		got, e := exactOrdinaryReadMessage(tg.MessageClassArray{m}, peer, 17)
		if got != nil || MediaReadDiagnostic(e) != "message/unexpected_response" || ordinaryMayRetryMain(e) {
			t.Fatal("malformed entry could invoke fallback")
		}
	}
}

type ordinaryPrefetchRPC struct {
	raw              []byte
	forbid, nilReply bool
	calls            atomic.Int32
	second           chan struct{}
}

func (f *ordinaryPrefetchRPC) Invoke(_ context.Context, input bin.Encoder, out bin.Decoder) error {
	f.calls.Add(1)
	r, ok := input.(*tg.UploadGetFileRequest)
	if f.forbid || !ok {
		return errors.New("synthetic wrong-client fetch")
	}
	loc, ok := r.Location.(*tg.InputDocumentFileLocation)
	if !ok || loc.ID != 99 || r.Offset < 0 || r.Offset >= int64(len(f.raw)) || r.Limit != 1048576 {
		return errors.New("synthetic invalid reference")
	}
	if f.nilReply {
		out.(*tg.UploadFileBox).File = (*tg.UploadFile)(nil)
		return nil
	}
	end := r.Offset + int64(r.Limit)
	if end > int64(len(f.raw)) {
		end = int64(len(f.raw))
	}
	out.(*tg.UploadFileBox).File = &tg.UploadFile{Bytes: append([]byte(nil), f.raw[r.Offset:end]...)}
	if r.Offset > 0 && f.second != nil {
		select {
		case f.second <- struct{}{}:
		default:
		}
	}
	return nil
}
func TestOrdinaryPrefetchOnlyResolvedClientAndNilFileDenial(t *testing.T) {
	raw := bytes.Repeat([]byte("0123456789"), 104866)
	other := &ordinaryPrefetchRPC{raw: raw, forbid: true}
	good := &ordinaryPrefetchRPC{raw: raw, second: make(chan struct{}, 1)}
	nilFile := &ordinaryPrefetchRPC{raw: raw, nilReply: true}
	bot, main, nilAPI := tg.NewClient(other), tg.NewClient(good), tg.NewClient(nilFile)
	oldConfig := ordinaryReadConfiguration.Load()
	oldIdentity := mainStorageIdentity.Load()
	oldAuthorized, oldRunning, oldReady := atomic.LoadInt32(&mainAuthorized), atomic.LoadInt32(&mainRunning), atomic.LoadInt32(&systemReady)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(oldConfig)
		mainStorageIdentity.Store(oldIdentity)
		atomic.StoreInt32(&mainAuthorized, oldAuthorized)
		atomic.StoreInt32(&mainRunning, oldRunning)
		atomic.StoreInt32(&systemReady, oldReady)
	})
	gen, id := &ordinaryReadConfig{group: "-100123"}, &storageIdentity{userID: 42}
	ordinaryReadConfiguration.Store(gen)
	mainStorageIdentity.Store(id)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	scope := &ordinaryReadScope{key: ordinaryScopeKey{gen, id, ordinaryPeer{"channel", 123}}, mainAPI: main, apis: []*tg.Client{bot, nilAPI}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &tgFileReader{ctx: ctx, cancel: cancel, api: main, loc: &tg.InputDocumentFileLocation{ID: 99}, scope: scope, size: int64(len(raw)), prefetchChunks: make(map[int64][]byte), prefetchSem: make(chan struct{}, 1)}
	buf := make([]byte, 600*1024)
	n, e := r.Read(buf)
	if e != nil || n != len(buf) {
		t.Fatal("first chunk failed")
	}
	first := append([]byte(nil), buf...)
	buf = make([]byte, 4096)
	n, e = r.Read(buf)
	if e != nil || n != len(buf) {
		t.Fatal("midpoint read failed")
	}
	first = append(first, buf...)
	select {
	case <-good.second:
	case <-time.After(3 * time.Second):
		t.Fatal("prefetch did not use resolved main client")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.prefetchMu.Lock()
		ready := len(r.prefetchChunks[1048576]) > 0
		r.prefetchMu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prefetch cache missing")
		}
		time.Sleep(time.Millisecond)
	}
	rest, e := io.ReadAll(r)
	if e != nil || !bytes.Equal(append(first, rest...), raw) || other.calls.Load() != 0 || nilFile.calls.Load() != 0 || good.calls.Load() != 2 {
		t.Fatal("prefetch client or original bytes changed")
	}
	if b, e := r.fetchChunk(nilAPI, 0, 1048576); b != nil || MediaReadDiagnostic(e) != "fetch/unexpected_response" {
		t.Fatal("nil UploadFile should be denied")
	}
}

func TestOrdinaryV1LiveScopedRoundRobinIntersectsCurrentPool(t *testing.T) {
	main, bot1, bot2, unbound := &tg.Client{}, &tg.Client{}, &tg.Client{}, &tg.Client{}
	oldConfig := ordinaryReadConfiguration.Load()
	oldIdentity := mainStorageIdentity.Load()
	oldAuthorized, oldRunning, oldReady := atomic.LoadInt32(&mainAuthorized), atomic.LoadInt32(&mainRunning), atomic.LoadInt32(&systemReady)
	counter := atomic.LoadUint32(&botCounter)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(oldConfig)
		mainStorageIdentity.Store(oldIdentity)
		atomic.StoreInt32(&mainAuthorized, oldAuthorized)
		atomic.StoreInt32(&mainRunning, oldRunning)
		atomic.StoreInt32(&systemReady, oldReady)
		atomic.StoreUint32(&botCounter, counter)
	})
	gen, id := &ordinaryReadConfig{group: "-100123"}, &storageIdentity{userID: 42}
	ordinaryReadConfiguration.Store(gen)
	mainStorageIdentity.Store(id)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	live := []*tg.Client{main, bot1, bot2, unbound}
	scope := &ordinaryReadScope{key: ordinaryScopeKey{gen, id, ordinaryPeer{"channel", 123}}, mainAPI: main, apis: []*tg.Client{main, bot1, bot2}, active: func() []*tg.Client { return live }}
	atomic.StoreUint32(&botCounter, 0)
	if scope.nextAPI() != bot1 || scope.nextAPI() != bot2 || scope.nextAPI() != main {
		t.Fatal("V1 live order/round-robin changed")
	}
	live = []*tg.Client{bot2, unbound}
	if scope.nextAPI() != bot2 || scope.canResolve(bot1) || scope.canResolve(unbound) || !scope.canResolve(main) {
		t.Fatal("cooled/removed or unbound client admitted")
	}
	live = []*tg.Client{unbound}
	if scope.nextAPI() != main {
		t.Fatal("all pinned cooled/unavailable did not select verified main")
	}
	live = []*tg.Client{bot1}
	if scope.nextAPI() != bot1 {
		t.Fatal("known client warming up not restored")
	}
	ordinaryReadConfiguration.Store(&ordinaryReadConfig{group: "-100456"})
	if scope.nextAPI() != nil || scope.canResolve(main) {
		t.Fatal("changed group accepted")
	}
}
