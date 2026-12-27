package tgclient

// Dedicated encrypted backup documents. Uses prior ordinary storage
// generation proof ONLY to pin the verified main client and typed peer;
// never uses ordinary location caches, bot fallback, or delete helpers.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
	"regexp"
	"telecloud/backupv2"
	"telecloud/config"
	"time"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

const backupDocumentMax = (32 << 20) + 28

var backupOpaqueMarker = regexp.MustCompile("^drivecloud-backup-v2-[0-9a-f]{32}-(manifest|part-[0-9]{4})$")
var backupOwnerMarker = regexp.MustCompile("^[0-9a-f]{32}$")

type BackupTelegramStore struct {
	pinned *ordinaryReadScope
	peer   tg.InputPeerClass
	scope  backupv2.Scope
}

func NewBackupTelegramStore(ctx context.Context, cfg *config.Config, ownerID string) (*BackupTelegramStore, error) {
	if !backupOwnerMarker.MatchString(ownerID) || ctx.Err() != nil {
		return nil, backupv2.ErrScope
	}
	p, e := bindOrdinaryReadScope(cfg)
	if e != nil {
		return nil, backupv2.ErrScope
	}
	typed := p.key.peer
	if typed.kind != "channel" && typed.kind != "chat" && typed.kind != "self" {
		return nil, backupv2.ErrScope
	}
	peer, e := resolveLogGroup(ctx, p.mainAPI, p.key.config.group)
	if e != nil || !typed.matchesResolved(peer) || !p.still() {
		return nil, backupv2.ErrScope
	}
	return &BackupTelegramStore{p, peer, backupv2.Scope{OwnerID: ownerID, AccountID: p.key.identity.userID, PeerKind: typed.kind, PeerID: typed.id}}, nil
}
func (s *BackupTelegramStore) CurrentScope(ctx context.Context) (backupv2.Scope, error) {
	if s == nil || s.pinned == nil || ctx.Err() != nil || !s.pinned.still() || !s.pinned.key.peer.matchesResolved(s.peer) {
		return backupv2.Scope{}, backupv2.ErrScope
	}
	return s.scope, nil
}
func (s *BackupTelegramStore) still(ctx context.Context, scope backupv2.Scope) bool {
	actual, e := s.CurrentScope(ctx)
	return e == nil && actual == scope
}
func verifyBackupDocument(peer ordinaryPeer, account int64, m *tg.Message, id int, docID int64, marker string, size, minDate, maxDate int64) (*tg.Document, error) {
	if !backupOpaqueMarker.MatchString(marker) || m == nil || id <= 0 || m.ID != id || !peer.matchesMessage(m.PeerID) || account <= 0 || !m.Out || m.Message != marker || size <= 0 || size > backupDocumentMax || m.Date <= 0 {
		return nil, backupv2.ErrIntegrity
	}
	if minDate > 0 && int64(m.Date) < minDate || maxDate > 0 && int64(m.Date) > maxDate {
		return nil, backupv2.ErrIntegrity
	}
	// No forwarded/anonymous/channel-post authorship. Self messages may omit
	// FromID; exact self dialog + outgoing + no forward proves same account.
	if _, forwarded := m.GetFwdFrom(); forwarded {
		return nil, backupv2.ErrIntegrity
	}
	if from, ok := m.FromID.(*tg.PeerUser); ok {
		if from == nil || from.UserID != account {
			return nil, backupv2.ErrIntegrity
		}
	} else if m.FromID != nil || peer.kind != "self" || peer.id != account {
		return nil, backupv2.ErrIntegrity
	}
	media, ok := m.Media.(*tg.MessageMediaDocument)
	if !ok || media == nil {
		return nil, backupv2.ErrIntegrity
	}
	doc, ok := media.Document.(*tg.Document)
	if !ok || doc == nil || doc.ID <= 0 || docID > 0 && doc.ID != docID || doc.Size != size || doc.MimeType != "application/octet-stream" {
		return nil, backupv2.ErrIntegrity
	}
	n := 0
	for _, a := range doc.Attributes {
		if f, ok := a.(*tg.DocumentAttributeFilename); ok {
			if f == nil || f.FileName != marker+".bin" {
				return nil, backupv2.ErrIntegrity
			}
			n++
		}
	}
	if n != 1 {
		return nil, backupv2.ErrIntegrity
	}
	return doc, nil
}
func backupMessages(response tg.MessagesMessagesClass) (tg.MessageClassArray, int, bool) {
	switch m := response.(type) {
	case *tg.MessagesMessages:
		if m != nil {
			return m.Messages, len(m.Messages), true
		}
	case *tg.MessagesMessagesSlice:
		if m != nil {
			return m.Messages, m.Count, true
		}
	case *tg.MessagesChannelMessages:
		if m != nil {
			return m.Messages, m.Count, true
		}
	}
	return nil, 0, false
}
func verifyBackupResponse(peer ordinaryPeer, account int64, response tg.MessagesMessagesClass, r backupv2.Ref, marker string, size, minDate, maxDate int64) (*tg.Document, error) {
	if r.MessageID <= 0 || r.MessageID > math.MaxInt32 {
		return nil, backupv2.ErrIntegrity
	}
	msgs, _, ok := backupMessages(response)
	if !ok || len(msgs) > 10 {
		return nil, backupv2.ErrIntegrity
	}
	m, e := exactOrdinaryReadMessage(msgs, peer, int(r.MessageID))
	if e != nil {
		return nil, backupv2.ErrIntegrity
	}
	return verifyBackupDocument(peer, account, m, int(r.MessageID), r.DocumentID, marker, size, minDate, maxDate)
}
func (s *BackupTelegramStore) document(ctx context.Context, scope backupv2.Scope, r backupv2.Ref, marker string, size, minDate, maxDate int64) (*tg.Document, error) {
	if !s.still(ctx, scope) || r.MessageID <= 0 || r.MessageID > math.MaxInt32 || !backupOpaqueMarker.MatchString(marker) {
		return nil, backupv2.ErrScope
	}
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: int(r.MessageID)}}
	var result tg.MessagesMessagesClass
	var e error
	if ch, ok := s.peer.(*tg.InputPeerChannel); ok {
		result, e = s.pinned.mainAPI.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: ch.ChannelID, AccessHash: ch.AccessHash}, ID: ids})
	} else {
		result, e = s.pinned.mainAPI.MessagesGetMessages(ctx, ids)
	}
	if e != nil || !s.still(ctx, scope) {
		return nil, backupv2.ErrStorage
	}
	return verifyBackupResponse(s.pinned.key.peer, scope.AccountID, result, r, marker, size, minDate, maxDate)
}
func backupSentID(result tg.UpdatesClass, peer ordinaryPeer, marker string) (int, error) {
	var updates []tg.UpdateClass
	switch v := result.(type) {
	case *tg.UpdateShortSentMessage:
		if v != nil && v.ID > 0 {
			return v.ID, nil
		}
	case *tg.Updates:
		if v != nil {
			updates = v.Updates
		}
	case *tg.UpdatesCombined:
		if v != nil {
			updates = v.Updates
		}
	}
	found, count := 0, 0
	for _, update := range updates {
		var m tg.MessageClass
		switch x := update.(type) {
		case *tg.UpdateNewMessage:
			m = x.Message
		case *tg.UpdateNewChannelMessage:
			m = x.Message
		}
		if msg, ok := m.(*tg.Message); ok && msg != nil && msg.ID > 0 && msg.Message == marker && peer.matchesMessage(msg.PeerID) {
			found = msg.ID
			count++
		}
	}
	if count != 1 {
		return 0, backupv2.ErrStorage
	}
	return found, nil
}
func (s *BackupTelegramStore) Put(ctx context.Context, scope backupv2.Scope, marker string, data []byte) (backupv2.Ref, error) {
	var r backupv2.Ref
	if !backupOpaqueMarker.MatchString(marker) || len(data) < 28 || len(data) > backupDocumentMax || !s.still(ctx, scope) {
		return r, backupv2.ErrNotWritten
	}
	// Shared bounded upload admission. No ordinary task or owner record created;
	// no actual DB/file name or plaintext key reaches Telegram.
	sem := uploadSemaphore
	if sem == nil {
		return r, backupv2.ErrNotWritten
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return r, backupv2.ErrNotWritten
	}
	if !s.still(ctx, scope) {
		return r, backupv2.ErrNotWritten
	}
	up := uploader.NewUploader(s.pinned.mainAPI).WithThreads(2).WithPartSize(uploader.MaximumPartSize)
	f, e := up.Upload(ctx, uploader.NewUpload(marker+".bin", bytes.NewReader(data), int64(len(data))))
	if e != nil || !s.still(ctx, scope) {
		return r, backupv2.ErrNotWritten
	}
	now := time.Now().UTC().Unix()
	result, e := message.NewSender(s.pinned.mainAPI).To(s.peer).Media(ctx, message.UploadedDocument(f, html.String(nil, marker)).Filename(marker+".bin").MIME("application/octet-stream").ForceFile(true))
	if e != nil {
		return r, backupv2.ErrStorage
	}
	id, e := backupSentID(result, s.pinned.key.peer, marker)
	if e != nil {
		return r, backupv2.ErrStorage
	}
	// Retain the exact positive known message on any later validation failure.
	r.MessageID = int64(id)
	d, e := s.document(ctx, scope, r, marker, int64(len(data)), now-5, time.Now().UTC().Unix()+30)
	if e != nil {
		return r, e
	}
	r.DocumentID = d.ID
	if !s.still(ctx, scope) {
		return r, backupv2.ErrScope
	}
	return r, nil
}

type backupBoundedWriter struct {
	buf bytes.Buffer
	max int
}

func (w *backupBoundedWriter) Write(p []byte) (int, error) {
	if len(p) > w.max-w.buf.Len() {
		return 0, backupv2.ErrIntegrity
	}
	return w.buf.Write(p)
}

var _ io.Writer = (*backupBoundedWriter)(nil)

func (s *BackupTelegramStore) Get(ctx context.Context, scope backupv2.Scope, r backupv2.Ref, marker string, maxBytes int) ([]byte, error) {
	if r.DocumentID <= 0 || maxBytes < 28 || maxBytes > backupDocumentMax || !s.still(ctx, scope) {
		return nil, backupv2.ErrIntegrity
	}
	d, e := s.document(ctx, scope, r, marker, int64(maxBytes), 0, 0)
	if e != nil {
		return nil, e
	}
	w := &backupBoundedWriter{max: maxBytes}
	if !s.still(ctx, scope) {
		return nil, backupv2.ErrScope
	}
	_, e = s.pinned.key.identity.client.Download(d.AsInputDocumentFileLocation()).Stream(ctx, w)
	if e != nil || !s.still(ctx, scope) || w.buf.Len() != maxBytes {
		return nil, backupv2.ErrIntegrity
	}
	return w.buf.Bytes(), nil
}
func (s *BackupTelegramStore) FindExact(ctx context.Context, scope backupv2.Scope, marker string, size int, sha string, created int64, known backupv2.Ref) (backupv2.Ref, error) {
	var r backupv2.Ref
	if !s.still(ctx, scope) || !backupOpaqueMarker.MatchString(marker) || size < 28 || size > backupDocumentMax || created <= 5 || created > time.Now().UTC().Unix()+30 || created+7260 > math.MaxInt32 {
		return r, backupv2.ErrScope
	}
	digest, e := hex.DecodeString(sha)
	if e != nil || len(digest) != 32 || hex.EncodeToString(digest) != sha {
		return r, backupv2.ErrInvalid
	}
	minDate, maxDate := created-5, created+7260
	if known.MessageID > 0 {
		d, e := s.document(ctx, scope, known, marker, int64(size), minDate, maxDate)
		if e != nil {
			return r, e
		}
		r = backupv2.Ref{MessageID: known.MessageID, DocumentID: d.ID}
	} else {
		result, e := s.pinned.mainAPI.MessagesSearch(ctx, &tg.MessagesSearchRequest{Peer: s.peer, Q: marker, Filter: &tg.InputMessagesFilterDocument{}, MinDate: int(minDate), MaxDate: int(maxDate), Limit: 10})
		if e != nil || !s.still(ctx, scope) {
			return r, backupv2.ErrStorage
		}
		msgs, total, ok := backupMessages(result)
		if !ok || total != len(msgs) || len(msgs) > 10 {
			return r, backupv2.ErrIntegrity
		}
		count := 0
		for _, entry := range msgs {
			m, ok := entry.(*tg.Message)
			if !ok || m == nil {
				continue
			}
			d, e := verifyBackupDocument(s.pinned.key.peer, scope.AccountID, m, m.ID, 0, marker, int64(size), minDate, maxDate)
			if e != nil {
				continue
			}
			count++
			r = backupv2.Ref{MessageID: int64(m.ID), DocumentID: d.ID}
		}
		if count != 1 {
			return backupv2.Ref{}, backupv2.ErrIntegrity
		}
	}
	// Fresh exact read plus full ciphertext SHA before reporting resolved.
	data, e := s.Get(ctx, scope, r, marker, size)
	if e != nil {
		return backupv2.Ref{}, e
	}
	got := sha256.Sum256(data)
	if !bytes.Equal(digest, got[:]) || !s.still(ctx, scope) {
		return backupv2.Ref{}, backupv2.ErrIntegrity
	}
	return r, nil
}

var _ backupv2.Store = (*BackupTelegramStore)(nil)
var _ backupv2.Finder = (*BackupTelegramStore)(nil)
