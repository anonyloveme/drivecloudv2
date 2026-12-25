package tgclient

// Dedicated Base64 storage adapter. Never uses the ordinary file/task pipeline,
// ID-only download cache, bot fallback, or a username/filename from HTTP.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"telecloud/config"
	"telecloud/vault"
)

type VaultStorage struct{ cfg *config.Config }

func NewVaultStorage(cfg *config.Config) *VaultStorage { return &VaultStorage{cfg: cfg} }

var vaultMarker = regexp.MustCompile("^drivecloud-base64-vault-v1-[0-9a-f-]{36}\\.bin$")

type vaultBoundPeer struct {
	identity *storageIdentity
	api      *tg.Client
	scope    string
	peer     tg.InputPeerClass
}

func (v *VaultStorage) Scope(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tgMu.Lock()
	defer tgMu.Unlock()
	i := mainStorageIdentity.Load()
	if v.cfg == nil || i == nil || i.client == nil || Client != i.client || !IsSystemReady() {
		return "", vault.ErrStorage
	}
	scope := currentOverwriteScope(v.cfg)
	if scope == "" || currentOverwriteScope(AppConfig) != scope {
		return "", vault.ErrStorage
	}
	return scope, nil
}
func (v *VaultStorage) bind(ctx context.Context, scope string) (vaultBoundPeer, error) {
	var b vaultBoundPeer
	tgMu.Lock()
	i := mainStorageIdentity.Load()
	if v.cfg == nil || i == nil || i.client == nil || Client != i.client || !IsSystemReady() {
		tgMu.Unlock()
		return b, vault.WithDiagnostic(vault.ErrStorage, "scope_unavailable")
	}
	if scope == "" || currentOverwriteScope(v.cfg) != scope || currentOverwriteScope(AppConfig) != scope {
		tgMu.Unlock()
		return b, vault.WithDiagnostic(vault.ErrStorage, "scope_mismatch")
	}
	group := v.cfg.LogGroupID
	api := i.client.API()
	tgMu.Unlock()
	peer, e := resolveLogGroup(ctx, api, group)
	if e != nil {
		return b, vault.WithDiagnostic(vault.ErrStorage, "peer_resolve_failed")
	}
	switch peer.(type) {
	case *tg.InputPeerChannel, *tg.InputPeerChat, *tg.InputPeerSelf:
	default:
		return b, vault.WithDiagnostic(vault.ErrStorage, "peer_type_unsupported")
	}
	b = vaultBoundPeer{identity: i, api: api, scope: scope, peer: peer}
	if !v.still(ctx, b) {
		return vaultBoundPeer{}, vault.WithDiagnostic(vault.ErrStorage, "scope_changed")
	}
	return b, nil
}
func (v *VaultStorage) still(ctx context.Context, b vaultBoundPeer) bool {
	scope, e := v.Scope(ctx)
	return e == nil && scope == b.scope && mainStorageIdentity.Load() == b.identity
}
func peerMatches(peer tg.InputPeerClass, actual tg.PeerClass, userID int64) bool {
	switch p := peer.(type) {
	case *tg.InputPeerChannel:
		q, ok := actual.(*tg.PeerChannel)
		return ok && p != nil && q != nil && p.ChannelID > 0 && p.ChannelID == q.ChannelID
	case *tg.InputPeerChat:
		q, ok := actual.(*tg.PeerChat)
		return ok && p != nil && q != nil && p.ChatID > 0 && p.ChatID == q.ChatID
	case *tg.InputPeerSelf:
		q, ok := actual.(*tg.PeerUser)
		return ok && p != nil && q != nil && userID > 0 && q.UserID == userID
	}
	return false
}
func verifyVaultMessage(b vaultBoundPeer, m *tg.Message, id int, marker string, size int64) (*tg.Document, bool) {
	d, reason := classifyVaultMessage(b, m, id, marker, size)
	return d, reason == ""
}

// The strict path for uploads, ordinary fetch/delete, and unknown discovery.
func classifyVaultMessage(b vaultBoundPeer, m *tg.Message, id int, marker string, size int64) (*tg.Document, vault.DiagnosticCode) {
	d, reason := classifyVaultDocumentIdentity(b, m, id, marker, size)
	if reason != "" {
		return nil, reason
	}
	reason = classifyVaultFilename(d, marker)
	if reason != "" {
		return nil, reason
	}
	return d, ""
}

// Independent identity guard; filename policy is layered on top.
func classifyVaultDocumentIdentity(b vaultBoundPeer, m *tg.Message, id int, marker string, size int64) (*tg.Document, vault.DiagnosticCode) {
	if b.identity == nil || b.identity.userID <= 0 {
		return nil, "scope_unavailable"
	}
	if m == nil {
		return nil, "message_missing"
	}
	if m.ID != id {
		return nil, "message_id_mismatch"
	}
	if !peerMatches(b.peer, m.PeerID, b.identity.userID) {
		return nil, "peer_mismatch"
	}
	if m.Message != marker {
		return nil, "marker_mismatch"
	}
	md, ok := m.Media.(*tg.MessageMediaDocument)
	if !ok || md == nil {
		return nil, "media_not_document"
	}
	d, ok := md.Document.(*tg.Document)
	if !ok || d == nil {
		return nil, "document_missing"
	}
	if d.ID <= 0 {
		return nil, "document_id_invalid"
	}
	if d.Size != size {
		return nil, "size_mismatch"
	}
	if d.MimeType != "application/octet-stream" {
		if strings.EqualFold(strings.TrimSpace(d.MimeType), "application/octet-stream") {
			return nil, "mime_normalized"
		}
		return nil, "mime_mismatch"
	}
	return d, ""
}

func classifyVaultFilename(d *tg.Document, marker string) vault.DiagnosticCode {
	hasFilename, normalized := false, false
	for _, attr := range d.Attributes {
		if f, ok := attr.(*tg.DocumentAttributeFilename); ok && f != nil {
			hasFilename = true
			if f.FileName == marker {
				return ""
			}
			if strings.EqualFold(strings.TrimSpace(f.FileName), marker) {
				normalized = true
			}
		}
	}
	if !hasFilename {
		return "filename_missing"
	}
	if normalized {
		return "filename_normalized"
	}
	return "filename_mismatch"
}

// This path is deliberately unavailable to Put, unknown discovery and Delete.
// Initial adoption requires a positive message reference persisted from the
// original send, no previously verified document ID, explicit own authorship,
// and a date within the reservation+transfer window. The caller must hash the
// complete downloaded bytes before persisting the returned fingerprint.
// A later fetch uses the exact stored document ID and fingerprint, including date.
func classifyRecoveredVaultMessage(b vaultBoundPeer, m *tg.Message, marker string, p vault.Part, created int64) (*tg.Document, string, vault.DiagnosticCode) {
	if !vaultMarker.MatchString(marker) || p.MessageID <= 0 || p.Size <= 0 || p.Size > vault.MaxBytes {
		return nil, "", "invalid_reference"
	}
	if created > 0 {
		if p.DocumentID != 0 || p.RecoveryFingerprint != "" {
			return nil, "", "invalid_reference"
		}
	} else if p.DocumentID <= 0 || !vault.ValidRecoveryFingerprint(p.RecoveryFingerprint) {
		return nil, "", "invalid_reference"
	}
	d, reason := classifyVaultDocumentIdentity(b, m, p.MessageID, marker, p.Size)
	if reason != "" {
		return nil, "", reason
	}
	if p.DocumentID > 0 && p.DocumentID != d.ID {
		return nil, "", "document_id_mismatch"
	}
	author, ok := m.FromID.(*tg.PeerUser)
	if !m.Out || !ok || author == nil || author.UserID != b.identity.userID {
		return nil, "", "recovery_author_mismatch"
	}
	// Reservation permits 10 min before upload and a 15 min transfer.
	if m.Date <= 0 || created > 0 && (int64(m.Date) < created || int64(m.Date)-created > 25*60) {
		return nil, "", "recovery_date_mismatch"
	}
	// Never silently select among conflicting attributes or adopt unnamed media.
	var filename string
	count := 0
	for _, a := range d.Attributes {
		if f, ok := a.(*tg.DocumentAttributeFilename); ok {
			count++
			if f != nil {
				filename = f.FileName
			}
		}
	}
	if count != 1 || filename == "" || len(filename) > 4096 {
		return nil, "", "recovery_filename_ambiguous"
	}
	// This binds one mismatched attribute to the opaque marker and date.
	// Never log or persist any part of the raw Telegram filename.
	if filename == marker {
		return nil, "", "recovery_filename_changed"
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("drivecloud-vault-recovered-filename-v1\x00%s\x00%d\x00%s", marker, m.Date, filename)))
	fingerprint := hex.EncodeToString(digest[:])
	if p.RecoveryFingerprint != "" && p.RecoveryFingerprint != fingerprint {
		return nil, "", "recovery_filename_changed"
	}
	return d, fingerprint, ""
}

func classifyVaultRPC(err error, channel bool) vault.DiagnosticCode {
	if errors.Is(err, context.DeadlineExceeded) {
		return "rpc_timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "rpc_cancelled"
	}
	if rpc, ok := tgerr.As(err); ok {
		// Only our own fixed classifications. Never serialize the RPC's raw error
		// message, code arguments, or a string supplied by the remote service.
		switch rpc.Type {
		case "CHANNEL_INVALID", "PEER_ID_INVALID":
			return "rpc_peer_invalid"
		case "CHANNEL_PRIVATE", "CHAT_ADMIN_REQUIRED":
			return "rpc_access_denied"
		case "MESSAGE_ID_INVALID", "MSG_ID_INVALID":
			return "rpc_message_invalid"
		case "AUTH_KEY_UNREGISTERED", "SESSION_REVOKED", "USER_DEACTIVATED":
			return "rpc_auth_unavailable"
		case "FLOOD_WAIT", "FLOOD_PREMIUM_WAIT":
			return "rpc_rate_limited"
		}
	}
	if channel {
		return "rpc_channel_read_failed"
	}
	return "rpc_message_read_failed"
}

func exactVaultResponseMessage(messages tg.MessagesMessagesClass, id int) (*tg.Message, vault.DiagnosticCode) {
	var msgs []tg.MessageClass
	switch m := messages.(type) {
	case *tg.MessagesMessages:
		if m == nil {
			return nil, "rpc_response_type"
		}
		msgs = m.Messages
	case *tg.MessagesMessagesSlice:
		if m == nil {
			return nil, "rpc_response_type"
		}
		msgs = m.Messages
	case *tg.MessagesChannelMessages:
		if m == nil {
			return nil, "rpc_response_type"
		}
		msgs = m.Messages
	default:
		return nil, "rpc_response_type"
	}
	count := 0
	var selected *tg.Message
	var reason vault.DiagnosticCode = "message_missing"
	for _, entry := range msgs {
		switch m := entry.(type) {
		case *tg.Message:
			if m == nil || m.ID != id {
				continue
			}
			count++
			selected, reason = m, ""
		case *tg.MessageEmpty:
			if m != nil && m.ID == id {
				count++
				selected = nil
				reason = "message_empty"
			}
		case *tg.MessageService:
			if m != nil && m.ID == id {
				count++
				selected = nil
				reason = "message_wrong_type"
			}
		}
	}
	if count > 1 {
		return nil, "message_ambiguous"
	}
	return selected, reason
}

func classifyVaultResponse(b vaultBoundPeer, messages tg.MessagesMessagesClass, marker string, p vault.Part) (*tg.Document, vault.DiagnosticCode) {
	m, reason := exactVaultResponseMessage(messages, p.MessageID)
	if reason != "" {
		return nil, reason
	}
	d, reason := classifyVaultMessage(b, m, p.MessageID, marker, p.Size)
	if reason == "" && p.DocumentID > 0 && d.ID != p.DocumentID {
		return nil, "document_id_mismatch"
	}
	return d, reason
}

func getVaultMessage(ctx context.Context, b vaultBoundPeer, marker string, p vault.Part) (*tg.Message, error) {
	if !vaultMarker.MatchString(marker) || p.MessageID <= 0 || p.Size <= 0 || p.Size > vault.MaxBytes {
		return nil, vault.WithDiagnostic(vault.ErrStorage, "invalid_reference")
	}
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: p.MessageID}}
	var messages tg.MessagesMessagesClass
	var e error
	_, channel := b.peer.(*tg.InputPeerChannel)
	if ch, ok := b.peer.(*tg.InputPeerChannel); ok {
		messages, e = b.api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: ch.ChannelID, AccessHash: ch.AccessHash}, ID: ids})
	} else {
		messages, e = b.api.MessagesGetMessages(ctx, ids)
	}
	if e != nil {
		return nil, vault.WithDiagnostic(vault.ErrStorage, classifyVaultRPC(e, channel))
	}
	m, reason := exactVaultResponseMessage(messages, p.MessageID)
	if reason != "" {
		return nil, vault.WithDiagnostic(vault.ErrIntegrity, reason)
	}
	return m, nil
}

func getVaultDocument(ctx context.Context, b vaultBoundPeer, marker string, p vault.Part) (*tg.Document, error) {
	// This deliberately does not support recovered filenames.
	if p.RecoveryFingerprint != "" {
		return nil, vault.ErrIntegrity
	}
	m, e := getVaultMessage(ctx, b, marker, p)
	if e != nil {
		return nil, e
	}
	d, reason := classifyVaultMessage(b, m, p.MessageID, marker, p.Size)
	if reason == "" && p.DocumentID > 0 && d.ID != p.DocumentID {
		reason = "document_id_mismatch"
	}
	if reason != "" {
		return nil, vault.WithDiagnostic(vault.ErrIntegrity, reason)
	}
	return d, nil
}

// Explicit force-file TL request. Both InputFile.Name and the single filename
// attribute must match the opaque marker, never a local path or original name.
func vaultUploadedDocument(file tg.InputFileClass, marker string) *tg.InputMediaUploadedDocument {
	if !vaultMarker.MatchString(marker) {
		return nil
	}
	switch f := file.(type) {
	case *tg.InputFile:
		if f == nil || f.Name != marker {
			return nil
		}
	case *tg.InputFileBig:
		if f == nil || f.Name != marker {
			return nil
		}
	default:
		return nil
	}
	return &tg.InputMediaUploadedDocument{
		File: file, ForceFile: true, MimeType: "application/octet-stream",
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: marker}},
	}
}

type vaultUploadProgress struct{ fn func(int64) }

func (p vaultUploadProgress) Chunk(ctx context.Context, state uploader.ProgressState) error {
	if p.fn != nil {
		p.fn(state.Uploaded)
	}
	return ctx.Err()
}
func (v *VaultStorage) Put(ctx context.Context, scope, marker string, r io.Reader, size int64, progress func(int64)) (vault.Part, error) {
	var part vault.Part
	if !vaultMarker.MatchString(marker) || size <= 0 || size > vault.MaxBytes {
		return part, vault.ErrNoSend
	}
	b, e := v.bind(ctx, scope)
	if e != nil {
		return part, vault.ErrNoSend
	}
	// Share the existing upload admission bound, but never publish a Drive task.
	sem := uploadSemaphore
	if sem == nil {
		return part, vault.ErrNoSend
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return part, vault.ErrNoSend
	}
	up := uploader.NewUploader(b.api).WithPartSize(uploader.MaximumPartSize).WithThreads(2).WithProgress(vaultUploadProgress{fn: progress})
	file, e := up.Upload(ctx, uploader.NewUpload(marker, r, size))
	if e != nil {
		return part, vault.ErrNoSend
	}
	if !v.still(ctx, b) {
		return part, vault.ErrNoSend
	}
	// Unique opaque filename/caption only. One attempt, never retry an ambiguous send.
	media := vaultUploadedDocument(file, marker)
	if media == nil {
		return part, vault.ErrNoSend
	}
	result, e := message.NewSender(b.api).To(b.peer).Media(ctx, message.Media(media, html.String(nil, marker)))
	if e != nil {
		return part, vault.ErrStorage
	}
	var updates []tg.UpdateClass
	switch res := result.(type) {
	case *tg.Updates:
		updates = res.Updates
	case *tg.UpdatesCombined:
		updates = res.Updates
	case *tg.UpdateShortSentMessage:
		if res.ID > 0 {
			part = vault.Part{MessageID: res.ID, Size: size}
		}
	}
	for _, u := range updates {
		var msg tg.MessageClass
		switch m := u.(type) {
		case *tg.UpdateNewMessage:
			msg = m.Message
		case *tg.UpdateNewChannelMessage:
			msg = m.Message
		}
		if m, ok := msg.(*tg.Message); ok && m.ID > 0 && m.Message == marker && peerMatches(b.peer, m.PeerID, b.identity.userID) {
			part = vault.Part{MessageID: m.ID, Size: size}
			break
		}
	}
	if part.MessageID <= 0 {
		return part, vault.ErrStorage
	}
	if !v.still(ctx, b) {
		return part, vault.ErrStorage
	}
	doc, e := getVaultDocument(ctx, b, marker, part)
	if e != nil {
		return part, e
	}
	part.DocumentID = doc.ID
	if progress != nil {
		progress(size)
	}
	return part, nil
}
func (v *VaultStorage) Fetch(ctx context.Context, scope, marker string, p vault.Part, w io.Writer) error {
	if p.DocumentID <= 0 {
		return vault.ErrIntegrity
	}
	b, e := v.bind(ctx, scope)
	if e != nil {
		return e
	}
	var d *tg.Document
	if p.RecoveryFingerprint == "" {
		d, e = getVaultDocument(ctx, b, marker, p)
	} else {
		var m *tg.Message
		m, e = getVaultMessage(ctx, b, marker, p)
		if e == nil {
			var reason vault.DiagnosticCode
			d, _, reason = classifyRecoveredVaultMessage(b, m, marker, p, 0)
			if reason != "" {
				e = vault.WithDiagnostic(vault.ErrIntegrity, reason)
			}
		}
	}
	if e != nil {
		return e
	}
	if !v.still(ctx, b) {
		return vault.ErrStorage
	}
	// Pinned client, fresh exact metadata, no global message ID cache or bot fallback.
	if _, e = b.identity.client.Download(d.AsInputDocumentFileLocation()).Stream(ctx, w); e != nil {
		return vault.WithDiagnostic(vault.ErrStorage, "download_failed")
	}
	if !v.still(ctx, b) {
		return vault.WithDiagnostic(vault.ErrStorage, "scope_changed")
	}
	return nil
}
func (v *VaultStorage) Delete(ctx context.Context, scope, marker string, p vault.Part) error {
	// Never automatically delete a recovered-filename object, even if the
	// remote filename later changes to match the marker.
	if p.RecoveryFingerprint != "" {
		return vault.ErrDeleteBlocked
	}
	if p.DocumentID <= 0 {
		return vault.ErrIntegrity
	}
	b, e := v.bind(ctx, scope)
	if e != nil {
		return e
	}
	if _, e = getVaultDocument(ctx, b, marker, p); e != nil {
		return e
	}
	if !v.still(ctx, b) {
		return vault.ErrStorage
	}
	// Execute exactly the verified peer/ID, never use current config or fallback IDs.
	switch peer := b.peer.(type) {
	case *tg.InputPeerChannel:
		_, e = b.api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{Channel: &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash}, ID: []int{p.MessageID}})
	case *tg.InputPeerChat, *tg.InputPeerSelf:
		_, e = b.api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{Revoke: true, ID: []int{p.MessageID}})
	default:
		return errors.New("vault_peer_rejected")
	}
	if e != nil {
		return vault.ErrStorage
	}
	return nil
}

// Find only reads the exact opaque marker from the bound peer. Unknown-message
// adoption needs outgoing authorship by the main user; channel-anonymous or
// ambiguous hits fail closed and require operator reconciliation.
func (v *VaultStorage) Find(ctx context.Context, scope, marker string, size, created int64, expected vault.Part) (vault.Part, error) {
	var p vault.Part
	if !vaultMarker.MatchString(marker) || size <= 0 || size > vault.MaxBytes || created <= 0 {
		return p, vault.ErrReconcile
	}
	b, e := v.bind(ctx, scope)
	if e != nil {
		return p, e
	}
	if expected.MessageID > 0 {
		if expected.Size != size || expected.RecoveryFingerprint != "" {
			return p, vault.WithDiagnostic(vault.ErrReconcile, "invalid_reference")
		}
		m, e := getVaultMessage(ctx, b, marker, expected)
		if e != nil {
			return p, vault.WithDiagnostic(vault.ErrReconcile, vault.DiagnosticFrom(e))
		}
		doc, reason := classifyVaultMessage(b, m, expected.MessageID, marker, size)
		// The sole recovery exception is a positively identified send whose
		// document ID is not yet known. Unknown search below stays strict.
		if (reason == "filename_mismatch" || reason == "filename_normalized") && expected.DocumentID == 0 {
			var fingerprint string
			doc, fingerprint, reason = classifyRecoveredVaultMessage(b, m, marker, expected, created)
			if reason == "" {
				expected.RecoveryFingerprint = fingerprint
			}
		}
		if reason != "" {
			return p, vault.WithDiagnostic(vault.ErrReconcile, reason)
		}
		if expected.DocumentID > 0 && doc.ID != expected.DocumentID {
			return p, vault.WithDiagnostic(vault.ErrReconcile, "document_id_mismatch")
		}
		if !v.still(ctx, b) {
			return p, vault.WithDiagnostic(vault.ErrReconcile, "scope_changed")
		}
		expected.DocumentID = doc.ID
		return expected, nil
	}
	result, e := b.api.MessagesSearch(ctx, &tg.MessagesSearchRequest{Peer: b.peer, Q: marker, Filter: &tg.InputMessagesFilterDocument{}, MinDate: int(created - 5), Limit: 10})
	if e != nil {
		return p, vault.ErrReconcile
	}
	var msgs []tg.MessageClass
	var count int
	switch m := result.(type) {
	case *tg.MessagesMessages:
		msgs = m.Messages
		count = len(msgs)
	case *tg.MessagesMessagesSlice:
		msgs = m.Messages
		count = m.Count
	case *tg.MessagesChannelMessages:
		msgs = m.Messages
		count = m.Count
	}
	if count > len(msgs) || len(msgs) > 10 {
		return p, vault.ErrReconcile
	}
	matches := 0
	for _, entry := range msgs {
		m, ok := entry.(*tg.Message)
		if !ok {
			continue
		}
		d, ok := verifyVaultDiscovery(b, m, marker, size, created)
		if !ok {
			continue
		}
		matches++
		p = vault.Part{MessageID: m.ID, DocumentID: d.ID, Size: size}
	}
	if matches != 1 || p.DocumentID <= 0 || !v.still(ctx, b) {
		return vault.Part{}, vault.ErrReconcile
	}
	return p, nil
}

func verifyVaultDiscovery(b vaultBoundPeer, m *tg.Message, marker string, size, created int64) (*tg.Document, bool) {
	if m == nil || m.ID <= 0 || int64(m.Date) < created-5 || !m.Out {
		return nil, false
	}
	author, ok := m.FromID.(*tg.PeerUser)
	if _, self := b.peer.(*tg.InputPeerSelf); !self && (!ok || author.UserID != b.identity.userID) {
		return nil, false
	}
	return verifyVaultMessage(b, m, m.ID, marker, size)
}

var _ vault.Reconciler = (*VaultStorage)(nil)
var _ vault.Storage = (*VaultStorage)(nil)
