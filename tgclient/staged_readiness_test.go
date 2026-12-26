package tgclient

import (
	"bytes"
	"context"
	"errors"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"log"
	"strings"
	"testing"
)

type fakeStageStorage struct {
	data   []byte
	writes int
	fail   bool
}

func (s *fakeStageStorage) LoadSession(context.Context) ([]byte, error) {
	return append([]byte(nil), s.data...), nil
}
func (s *fakeStageStorage) StoreSession(_ context.Context, b []byte) error {
	s.writes++
	if s.fail {
		return errors.New("fixture write failed")
	}
	s.data = append([]byte(nil), b...)
	return nil
}
func TestStagedSessionBuffersPrePromotionAndFlushesExactlyOnce(t *testing.T) {
	backend := &fakeStageStorage{data: []byte(`{"session":"old"}`)}
	raw := append([]byte(nil), backend.data...)
	b, e := newBufferedMainSession(raw, backend)
	if e != nil {
		t.Fatal(e)
	}
	raw[0] = 'x'
	r, e := b.LoadSession(context.Background())
	if e != nil || string(r) != string(backend.data) {
		t.Fatal(e)
	}
	r[0] = 'x'
	latest := []byte(`{"session":"new"}`)
	if e = b.StoreSession(context.Background(), latest); e != nil {
		t.Fatal(e)
	}
	latest[0] = 'x'
	if backend.writes != 0 || !b.buffering() {
		t.Fatal("wrote to legacy DB before promotion")
	}
	got, e := b.LoadSession(context.Background())
	if e != nil || string(got) != `{"session":"new"}` {
		t.Fatal(e)
	}
	if e = b.promote(context.Background()); e != nil || backend.writes != 1 || string(backend.data) != `{"session":"new"}` || b.buffering() {
		t.Fatal(e)
	}
	if e = b.promote(context.Background()); e == nil || backend.writes != 1 {
		t.Fatal("repeat promotion")
	}
	if e = b.StoreSession(context.Background(), []byte(`{"session":"after"}`)); e != nil || backend.writes != 2 {
		t.Fatal(e)
	}
}
func TestStagedAbortOrInvalidBotAuthPreservesLegacyBytes(t *testing.T) {
	backend := &fakeStageStorage{data: []byte(`{"session":"legacy"}`)}
	b, e := newBufferedMainSession(backend.data, backend)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.StoreSession(context.Background(), []byte(`{"session":"attempt"}`)); e != nil {
		t.Fatal(e)
	}
	b.discard()
	if backend.writes != 0 || string(backend.data) != `{"session":"legacy"}` {
		t.Fatal("abort changed legacy session")
	}
	if _, e = b.LoadSession(context.Background()); e == nil {
		t.Fatal("discarded bytes returned")
	}
	if e = b.promote(context.Background()); e == nil {
		t.Fatal("discarded session promoted")
	}
}
func TestStagedInvalidOrFailedSessionFlushDenied(t *testing.T) {
	backend := &fakeStageStorage{data: []byte(`{"session":"old"}`), fail: true}
	if _, e := newBufferedMainSession([]byte("invalid"), backend); e == nil {
		t.Fatal("invalid existing session accepted")
	}
	b, e := newBufferedMainSession(backend.data, backend)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.StoreSession(context.Background(), []byte("invalid")); e == nil {
		t.Fatal("invalid new session accepted")
	}
	if e = b.StoreSession(context.Background(), []byte(`{"session":"new"}`)); e != nil {
		t.Fatal(e)
	}
	if e = b.promote(context.Background()); e == nil || !b.buffering() || string(backend.data) != `{"session":"old"}` {
		t.Fatal("failed flush falsely promoted")
	}
}

type stagedReadOnlyInvoker struct {
	mode  string
	calls []string
}

func (f *stagedReadOnlyInvoker) Invoke(_ context.Context, input bin.Encoder, out bin.Decoder) error {
	if f.mode == "denied" {
		return errors.New("fixture metadata denied")
	}
	switch req := input.(type) {
	case *tg.UsersGetFullUserRequest:
		f.calls = append(f.calls, "users.getFullUser")
		var id int64 = 7
		switch q := req.ID.(type) {
		case *tg.InputUserSelf:
		case *tg.InputUser:
			id = q.UserID
		default:
			return errors.New("wrong user request")
		}
		actual := id
		if f.mode == "wrong" {
			actual++
		}
		*out.(*tg.UsersUserFull) = tg.UsersUserFull{FullUser: tg.UserFull{ID: actual}, Users: []tg.UserClass{&tg.User{ID: actual, Self: id == 7, Deleted: f.mode == "deleted"}}}
	case *tg.ChannelsGetChannelsRequest:
		f.calls = append(f.calls, "channels.getChannels")
		if len(req.ID) != 1 || req.ID[0].(*tg.InputChannel).ChannelID != 12345 {
			return errors.New("wrong channel request")
		}
		id := int64(12345)
		if f.mode == "wrong" {
			id++
		}
		out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: id, AccessHash: 55, Left: f.mode == "left"}}}
	case *tg.ChannelsGetFullChannelRequest:
		f.calls = append(f.calls, "channels.getFullChannel")
		ch := req.Channel.(*tg.InputChannel)
		if ch.ChannelID != 12345 || ch.AccessHash != 55 {
			return errors.New("wrong resolved channel")
		}
		id := int64(12345)
		if f.mode == "wrong-full" {
			id++
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: id}}
	case *tg.MessagesGetChatsRequest:
		f.calls = append(f.calls, "messages.getChats")
		if len(req.ID) != 1 || req.ID[0] != 42 {
			return errors.New("wrong chat request")
		}
		id := int64(42)
		if f.mode == "wrong" {
			id++
		}
		out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Chat{ID: id, Left: f.mode == "left", Deactivated: f.mode == "deleted"}}}
	case *tg.MessagesGetFullChatRequest:
		f.calls = append(f.calls, "messages.getFullChat")
		if req.ChatID != 42 {
			return errors.New("wrong resolved chat")
		}
		id := int64(42)
		if f.mode == "wrong-full" {
			id++
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChatFull{ID: id}}
	default:
		// Reject every sender, upload, deletion, read-history or update RPC.
		f.calls = append(f.calls, "UNEXPECTED_MUTATING_OR_UNAPPROVED_RPC")
		return errors.New("non-metadata RPC rejected")
	}
	return nil
}
func TestStagedLogPeerMetadataOnlyNoSend(t *testing.T) {
	for _, tc := range []struct {
		peer, mode, want string
		ok               bool
	}{
		{"me", "", "users.getFullUser", true},
		{"self", "wrong", "users.getFullUser", false},
		{"7", "", "users.getFullUser", true},
		{"9", "", "users.getFullUser", true},
		{"9", "deleted", "users.getFullUser", false},
		{"-10012345", "", "channels.getChannels,channels.getFullChannel", true},
		{"-10012345", "wrong", "channels.getChannels", false},
		{"-10012345", "left", "channels.getChannels", false},
		{"-10012345", "wrong-full", "channels.getChannels,channels.getFullChannel", false},
		{"-42", "", "messages.getChats,messages.getFullChat", true},
		{"-42", "wrong", "messages.getChats", false},
		{"-42", "left", "messages.getChats", false},
		{"-42", "deleted", "messages.getChats", false},
		{"-42", "wrong-full", "messages.getChats,messages.getFullChat", false},
		{"-42", "denied", "", false},
		{"", "", "", false},
		{"-9223372036854775808", "", "", false},
		{"-100", "", "", false},
		{"0", "", "", false},
	} {
		t.Run(tc.peer+"/"+tc.mode, func(t *testing.T) {
			inv := &stagedReadOnlyInvoker{mode: tc.mode}
			e := verifyStagedLogPeer(context.Background(), tg.NewClient(inv), tc.peer, 7)
			if (e == nil) != tc.ok || strings.Join(inv.calls, ",") != tc.want {
				t.Fatal(e, inv.calls)
			}
		})
	}
}
func TestStagedSecretFreeBotMessagesAndShortTokenCooldown(t *testing.T) {
	// Constructor only: no Run(), API invocation, network or bot auth.
	previousClient, previousBots := Client, BotPool
	previousWriter := log.Writer()
	defer func() { Client = previousClient; BotPool = previousBots; log.SetOutput(previousWriter) }()
	Client = telegram.NewClient(1, "fixture", telegram.Options{})
	testBot := telegram.NewClient(1, "fixture", telegram.Options{})
	BotPool = []BotInstance{{Client: testBot, Token: "x"}}
	var output bytes.Buffer
	log.SetOutput(&output)
	MarkBotCooldown(testBot.API(), 1)
	if !strings.Contains(output.String(), "Bot #1 is rate-limited.") {
		t.Fatal("safe cooldown message missing")
	}
	if strings.Contains(botStartupMessage(1), "(") || strings.Contains(botSetupMessage(), "(") {
		t.Fatal("token-bearing startup template")
	}
}
