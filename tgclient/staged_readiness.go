package tgclient

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gotd/td/tg"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"telecloud/writers"
	"time"

	"github.com/gotd/td/telegram/message"
	"telecloud/config"
	"telecloud/database"
	"telecloud/utils"
)

const stagedSessionMax = 4 << 20

type sessionWriter interface {
	LoadSession(context.Context) ([]byte, error)
	StoreSession(context.Context, []byte) error
}

// Main userbot is initialized with the exact already-encrypted session
// decrypted once into private memory. Gotd session updates remain in memory
// until explicit irreversible promotion; no plaintext persisted or logged.
type bufferedMainSession struct {
	mu                         sync.Mutex
	backend                    sessionWriter
	data                       []byte
	dirty, promoted, discarded bool
}

func newBufferedMainSession(raw []byte, b sessionWriter) (*bufferedMainSession, error) {
	if len(raw) == 0 || len(raw) > stagedSessionMax || !json.Valid(raw) || b == nil {
		return nil, errors.New("staged_main_existing_session_invalid")
	}
	return &bufferedMainSession{backend: b, data: append([]byte(nil), raw...)}, nil
}
func (s *bufferedMainSession) LoadSession(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discarded {
		return nil, errors.New("staged_session_discarded")
	}
	if s.promoted {
		return s.backend.LoadSession(ctx)
	}
	return append([]byte(nil), s.data...), nil
}
func (s *bufferedMainSession) StoreSession(ctx context.Context, b []byte) error {
	if len(b) == 0 || len(b) > stagedSessionMax || !json.Valid(b) {
		return errors.New("staged_session_invalid_write")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discarded {
		return errors.New("staged_session_discarded")
	}
	if s.promoted {
		return s.backend.StoreSession(ctx, b)
	}
	clear(s.data)
	s.data = append([]byte(nil), b...)
	s.dirty = true
	return nil
}
func (s *bufferedMainSession) promote(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discarded || s.promoted {
		return errors.New("staged_session_promotion_invalid")
	}
	if s.dirty {
		if e := s.backend.StoreSession(ctx, s.data); e != nil {
			return errors.New("staged_session_persist_failed")
		}
	}
	clear(s.data)
	s.data = nil
	s.promoted = true
	return nil
}
func (s *bufferedMainSession) buffering() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.promoted && !s.discarded && len(s.data) > 0
}
func (s *bufferedMainSession) discard() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.promoted {
		return
	}
	clear(s.data)
	s.data = nil
	s.discarded = true
}

var stageMode atomic.Bool
var stageInitDone atomic.Bool
var stagePromoteStarted atomic.Bool
var stageState struct {
	sync.Mutex
	main       *bufferedMainSession
	botBuffers map[string]*bufferedMainSession
	bots       sync.WaitGroup
}

// Called only by opt-in staged main before any Telegram initialization.
func ConfigureStagedReadiness() error {
	if !stageMode.CompareAndSwap(false, true) {
		return errors.New("staged_already_configured")
	}
	SkipBotPool = true // no Telegram DM/bot connections before promotion
	return nil
}
func newExistingStagedMainSession() (*bufferedMainSession, error) {
	if !stageMode.Load() {
		return nil, errors.New("staged_mode_missing")
	}
	data, e := database.GetTGSession("main")
	if e != nil || len(data) == 0 {
		return nil, errors.New("staged_main_existing_session_missing")
	}
	raw, e := utils.DecryptAEAD(data)
	if e != nil {
		return nil, errors.New("staged_main_existing_session_invalid")
	}
	defer clear(raw)
	buffer, e := newBufferedMainSession(raw, &DBSessionStorage{SessionID: "main"})
	if e != nil {
		return nil, e
	}
	stageState.Lock()
	defer stageState.Unlock()
	if stageState.main != nil {
		return nil, errors.New("staged_duplicate_main_client_denied")
	}
	stageState.main = buffer
	return buffer, nil
}
func newExistingStagedBotSession(token string) (*bufferedMainSession, error) {
	if !stageMode.Load() || token == "" {
		return nil, errors.New("staged_bot_session_invalid")
	}
	encrypted, e := database.GetTGSession(token)
	if e != nil || len(encrypted) == 0 {
		return nil, errors.New("staged_existing_bot_session_missing")
	}
	raw, e := utils.DecryptAEAD(encrypted)
	if e != nil {
		return nil, errors.New("staged_existing_bot_session_invalid")
	}
	defer clear(raw)
	b, e := newBufferedMainSession(raw, &DBSessionStorage{SessionID: token})
	if e != nil {
		return nil, errors.New("staged_existing_bot_session_invalid")
	}
	stageState.Lock()
	defer stageState.Unlock()
	if stageState.botBuffers == nil {
		stageState.botBuffers = make(map[string]*bufferedMainSession)
	}
	if len(stageState.botBuffers) >= 64 || stageState.botBuffers[token] != nil {
		b.discard()
		return nil, errors.New("staged_bot_pool_limit_or_duplicate")
	}
	stageState.botBuffers[token] = b
	return b, nil
}
func markStagedInitializationDone() {
	if stageMode.Load() {
		stageInitDone.Store(true)
	}
}

type StagedTelegramEvidence struct {
	Authorized, Running, StorageIdentity, MainSessionBuffered, BotPoolParked bool
}

func StagedTelegramReadiness() StagedTelegramEvidence {
	if !stageMode.Load() || !stageInitDone.Load() || stagePromoteStarted.Load() {
		return StagedTelegramEvidence{}
	}
	stageState.Lock()
	b := stageState.main
	stageState.Unlock()
	tgMu.Lock()
	identity := mainStorageIdentity.Load()
	client := Client
	validIdentity := identity != nil && identity.client == client && identity.userID > 0 && client != nil
	tgMu.Unlock()
	BotPoolMu.Lock()
	parked := true
	for _, bot := range BotPool {
		if bot.Ctx != nil || bot.Cancel != nil {
			parked = false
			break
		}
	}
	BotPoolMu.Unlock()
	return StagedTelegramEvidence{IsAuthorized(), IsRunning() && IsSystemReady(), validIdentity, b != nil && b.buffering(), parked}
}

// Root external journal MUST already mark irreversible possible writes.
// Starts existing constructed bots ONLY ONCE, using existing main tgCtx; no
// replacement main client/restart or pre-promotion DM updates. Session flush
// and bot ingress may mutate V2 clone from this point, even if HTTP stays
// closed because activation later fails. No auto retry or session deletion.
func PromoteStagedClients(ctx context.Context, cfg *config.Config) error {
	ev := StagedTelegramReadiness()
	if !ev.Authorized || !ev.Running || !ev.StorageIdentity || !ev.MainSessionBuffered || !ev.BotPoolParked || !stagePromoteStarted.CompareAndSwap(false, true) {
		return errors.New("staged_telegram_readiness_unproven")
	}
	stageState.Lock()
	b := stageState.main
	stageState.Unlock()
	if b == nil || b.promote(ctx) != nil {
		return errors.New("staged_main_session_promotion_failed")
	}
	tgMu.Lock()
	parent := tgCtx
	tgMu.Unlock()
	if parent == nil || parent.Err() != nil {
		return errors.New("staged_main_context_unavailable")
	}
	var cancels []context.CancelFunc
	success := false
	defer func() {
		if !success {
			for _, cancel := range cancels {
				cancel()
			}
		}
	}()
	// The pool was constructed by InitClient but deliberately never started.
	// No public handler has run, so this is the sole pool activation point.
	BotPoolMu.Lock()
	n := len(BotPool)
	BotPoolMu.Unlock()
	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			return errors.New("staged_bot_activation_timeout")
		}
		BotPoolMu.Lock()
		if i >= len(BotPool) || BotPool[i].Ctx != nil || BotPool[i].Cancel != nil {
			BotPoolMu.Unlock()
			return errors.New("staged_bot_pool_changed")
		}
		bot := &BotPool[i]
		botCtx, cancel := context.WithCancel(parent)
		bot.Ctx = botCtx
		bot.Cancel = cancel
		BotPoolMu.Unlock()
		cancels = append(cancels, cancel)
		stageState.Lock()
		botBuffer := stageState.botBuffers[bot.Token]
		stageState.Unlock()
		if botBuffer == nil {
			return errors.New("staged_bot_session_buffer_missing")
		}
		ready := make(chan error, 1)
		stageState.bots.Add(1)
		botFinished := writers.RuntimeSession()
		go func() {
			defer botFinished()
			defer stageState.bots.Done()
			e := bot.Client.Run(botCtx, func(c context.Context) error {
				if _, e := bot.Client.Auth().Bot(c, bot.Token); e != nil {
					return e
				}
				// Normal log text only, after irreversible boundary, never upload/delete
				// user media as part of readiness. Verify exact configured storage peer.
				api := bot.Client.API()
				peer, e := resolveLogGroup(c, api, cfg.LogGroupID)
				if e != nil {
					return e
				}
				if _, e = message.NewSender(api).To(peer).Text(c, "DriveCloud V2 bot connectivity verified."); e != nil {
					return e
				}
				if e = botBuffer.promote(c); e != nil {
					return errors.New("staged_bot_session_persist_failed")
				}
				ready <- nil
				<-c.Done()
				return nil
			})
			if e != nil && botCtx.Err() == nil {
				BotPoolMu.Lock()
				bot.Deleted = true
				BotPoolMu.Unlock()
			}
			select {
			case ready <- errors.New("staged_bot_activation_failed"):
			default:
			}
			// Do NOT delete tg_sessions on auth-key error. Legacy session bytes are
			// preserved for review/recovery, regardless of this activation outcome.
		}()
		timer := time.NewTimer(15 * time.Second)
		select {
		case e := <-ready:
			timer.Stop()
			if e != nil {
				return errors.New("staged_bot_activation_failed")
			}
		case <-timer.C:
			return errors.New("staged_bot_activation_timeout")
		case <-ctx.Done():
			timer.Stop()
			return errors.New("staged_bot_activation_timeout")
		}
	}
	SkipBotPool = false
	success = true
	return nil
}
func DiscardUnpromotedStagedMain() {
	stageState.Lock()
	s := stageState.main
	stageState.Unlock()
	if s != nil {
		s.discard()
	}
	stageState.Lock()
	for _, b := range stageState.botBuffers {
		b.discard()
	}
	stageState.Unlock()
}
func WaitStagedBotClients(ctx context.Context) error {
	if !stageMode.Load() {
		return nil
	}
	done := make(chan struct{})
	go func() { stageState.bots.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return errors.New("staged_bot_shutdown_pending")
	}
}

// VerifyStagedLogGroupReadOnly verifies the exact authenticated main user's
// configured storage peer by metadata RPC only. It does NOT send a message,
// read message histories, change dialog state, or prove future write rights.
// Gotd session updates are still buffered until irreversible promotion.
func VerifyStagedLogGroupReadOnly(ctx context.Context, cfg *config.Config) error {
	if !stageMode.Load() || stagePromoteStarted.Load() || cfg == nil {
		return errors.New("staged_log_peer_unproven")
	}
	tgMu.Lock()
	client := Client
	ident := mainStorageIdentity.Load()
	tgMu.Unlock()
	if client == nil || ident == nil || ident.client != client || ident.userID <= 0 {
		return errors.New("staged_log_peer_unproven")
	}
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if e := verifyStagedLogPeer(readCtx, client.API(), cfg.LogGroupID, ident.userID); e != nil {
		return e
	}
	tgMu.Lock()
	same := Client == client && mainStorageIdentity.Load() == ident
	tgMu.Unlock()
	if !same || readCtx.Err() != nil {
		return errors.New("staged_log_peer_unproven")
	}
	return nil
}

// Separate from ordinary VerifyLogGroup, which deliberately writes startup
// messages. This helper has a fixed read-only RPC set and verifies exact IDs.
func verifyStagedLogPeer(ctx context.Context, api *tg.Client, configured string, self int64) error {
	fail := errors.New("staged_log_peer_unproven")
	if api == nil || self <= 0 || ctx.Err() != nil || configured == "" {
		return fail
	}
	if configured == "me" || configured == "self" {
		u, e := api.UsersGetFullUser(ctx, &tg.InputUserSelf{})
		if e != nil || u == nil || !stagedUserMetadataMatches(u, self, true) || ctx.Err() != nil {
			return fail
		}
		return nil
	}
	id, e := strconv.ParseInt(configured, 10, 64)
	if e != nil || id == 0 || id == math.MinInt64 {
		return fail
	}
	if id > 0 {
		var target tg.InputUserClass = &tg.InputUser{UserID: id}
		if id == self {
			target = &tg.InputUserSelf{}
		}
		u, e := api.UsersGetFullUser(ctx, target)
		if e != nil || u == nil || !stagedUserMetadataMatches(u, id, id == self) || ctx.Err() != nil {
			return fail
		}
		return nil
	}
	canonical := strconv.FormatInt(id, 10)
	if strings.HasPrefix(canonical, "-100") {
		chID, e := strconv.ParseInt(canonical[4:], 10, 64)
		if e != nil || chID <= 0 {
			return fail
		}
		ch, e := api.ChannelsGetChannels(ctx, []tg.InputChannelClass{&tg.InputChannel{ChannelID: chID}})
		if e != nil || ch == nil {
			return fail
		}
		var resolved *tg.Channel
		for _, item := range ch.GetChats() {
			if c, ok := item.(*tg.Channel); ok && c.ID == chID && !c.Left && !c.Min && !c.Restricted {
				if resolved != nil {
					return fail
				}
				resolved = c
			}
		}
		if resolved == nil {
			return fail
		}
		full, e := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: chID, AccessHash: resolved.AccessHash})
		if e != nil || full == nil || ctx.Err() != nil {
			return fail
		}
		exact, ok := full.FullChat.(*tg.ChannelFull)
		if !ok || exact.ID != chID {
			return fail
		}
		return nil
	}
	chatID := -id
	chats, e := api.MessagesGetChats(ctx, []int64{chatID})
	if e != nil || chats == nil {
		return fail
	}
	found := false
	for _, item := range chats.GetChats() {
		if c, ok := item.(*tg.Chat); ok && c.ID == chatID && !c.Left && !c.Deactivated {
			if found {
				return fail
			}
			found = true
		}
	}
	if !found {
		return fail
	}
	full, e := api.MessagesGetFullChat(ctx, chatID)
	if e != nil || full == nil || ctx.Err() != nil {
		return fail
	}
	exact, ok := full.FullChat.(*tg.ChatFull)
	if !ok || exact.ID != chatID {
		return fail
	}
	return nil
}
func stagedUserMetadataMatches(u *tg.UsersUserFull, id int64, mustSelf bool) bool {
	if u == nil || u.FullUser.ID != id {
		return false
	}
	found := false
	for _, item := range u.Users {
		if user, ok := item.(*tg.User); ok && user.ID == id && !user.Deleted && !user.Min && (!mustSelf || user.Self) {
			if found {
				return false
			}
			found = true
		}
	}
	return found
}
