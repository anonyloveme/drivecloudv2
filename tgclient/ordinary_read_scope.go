package tgclient

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"
	"telecloud/config"
)

var errOrdinaryScopeChanged = errors.New("storage_scope_changed")

// These are immutable generation tokens for reads from the currently configured
// Telegram peer. They do not reclassify legacy inventory rows as belonging to
// any historical peer. Such a migration requires separate durable metadata.
type ordinaryReadConfig struct{ group string }

var ordinaryReadConfiguration atomic.Pointer[ordinaryReadConfig]

type ordinaryPeer struct {
	kind string
	id   int64
}

func parseOrdinaryPeer(group string, userID int64) (ordinaryPeer, bool) {
	group = strings.TrimSpace(group)
	if group == "me" || group == "self" {
		return ordinaryPeer{"self", userID}, userID > 0
	}
	id, e := strconv.ParseInt(group, 10, 64)
	if e != nil || id == 0 {
		return ordinaryPeer{}, false
	}
	if id > 0 {
		return ordinaryPeer{"user", id}, true
	}
	n := strconv.FormatInt(id, 10)
	if strings.HasPrefix(n, "-100") {
		channelID, e := strconv.ParseInt(n[4:], 10, 64)
		return ordinaryPeer{"channel", channelID}, e == nil && channelID > 0
	}
	return ordinaryPeer{"chat", -id}, -id > 0
}
func (p ordinaryPeer) matchesResolved(peer tg.InputPeerClass) bool {
	switch v := peer.(type) {
	case *tg.InputPeerChannel:
		return v != nil && p.kind == "channel" && p.id > 0 && v.ChannelID == p.id
	case *tg.InputPeerChat:
		return v != nil && p.kind == "chat" && p.id > 0 && v.ChatID == p.id
	case *tg.InputPeerUser:
		return v != nil && p.kind == "user" && p.id > 0 && v.UserID == p.id
	case *tg.InputPeerSelf:
		return v != nil && p.kind == "self" && p.id > 0
	}
	return false
}
func (p ordinaryPeer) matchesMessage(peer tg.PeerClass) bool {
	switch v := peer.(type) {
	case *tg.PeerChannel:
		return v != nil && p.kind == "channel" && p.id > 0 && v.ChannelID == p.id
	case *tg.PeerChat:
		return v != nil && p.kind == "chat" && p.id > 0 && v.ChatID == p.id
	case *tg.PeerUser:
		return v != nil && (p.kind == "self" || p.kind == "user") && p.id > 0 && v.UserID == p.id
	}
	return false
}

type ordinaryScopeKey struct {
	config   *ordinaryReadConfig
	identity *storageIdentity // exact verified client/account generation
	peer     ordinaryPeer
}
type ordinaryLocationKey struct {
	scope     ordinaryScopeKey
	owner     string
	fileID    int
	messageID int
	size      int64
}
type ordinaryLocationCache struct {
	mu      sync.Mutex
	scope   ordinaryScopeKey
	entries map[ordinaryLocationKey]*cachedLocation
}

var ordinaryLocations ordinaryLocationCache

// Activation takes place while tgMu protects the verified main generation.
// A concurrent old lookup cannot repopulate the cache after invalidation.
func (c *ordinaryLocationCache) activate(key ordinaryScopeKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scope != key || c.entries == nil {
		c.scope = key
		c.entries = make(map[ordinaryLocationKey]*cachedLocation)
	}
}
func (c *ordinaryLocationCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scope = ordinaryScopeKey{}
	c.entries = nil
}

// The dynamic bot-pool updater may replace AppConfig without restarting the
// main client. If it ever brings a different peer, invalidate only that old
// config generation, not a newer one concurrently installed by InitClient.
func (c *ordinaryLocationCache) clearConfig(config *ordinaryReadConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scope.config == config {
		c.scope = ordinaryScopeKey{}
		c.entries = nil
	}
}
func invalidateChangedReadGroup(cfg *config.Config) {
	generation := ordinaryReadConfiguration.Load()
	if generation == nil {
		return
	}
	identity := mainStorageIdentity.Load()
	if cfg == nil || identity == nil {
		if ordinaryReadConfiguration.CompareAndSwap(generation, nil) {
			ordinaryLocations.clearConfig(generation)
		}
		return
	}
	old, ok := parseOrdinaryPeer(generation.group, identity.userID)
	next, ok2 := parseOrdinaryPeer(cfg.LogGroupID, identity.userID)
	if !ok || !ok2 || old != next {
		if ordinaryReadConfiguration.CompareAndSwap(generation, nil) {
			ordinaryLocations.clearConfig(generation)
		}
	}
}

func (c *ordinaryLocationCache) get(key ordinaryLocationKey, now time.Time) *cachedLocation {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scope != key.scope {
		return nil
	}
	v := c.entries[key]
	if v != nil && !now.Before(v.expiresAt) {
		delete(c.entries, key)
		return nil
	}
	return v
}
func (c *ordinaryLocationCache) put(key ordinaryLocationKey, v *cachedLocation) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scope != key.scope || c.entries == nil || v == nil {
		return false
	}
	c.entries[key] = v
	return true
}
func (c *ordinaryLocationCache) expire(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if v == nil || !now.Before(v.expiresAt) {
			delete(c.entries, k)
		}
	}
}

// Called under tgMu on client initialization or explicit group change/stop.
// A new config token is minted even if an account reuses the same group.
func resetOrdinaryReadConfig(group string) {
	group = strings.TrimSpace(group)
	if group == "" {
		ordinaryReadConfiguration.Store(nil)
	} else {
		ordinaryReadConfiguration.Store(&ordinaryReadConfig{group: group})
	}
	ordinaryLocations.clear()
}

// Existing setup writes the chosen group here rather than mutating it without
// invalidating readers. Reads stay closed until the next client initialization.
func SetStorageLogGroup(cfg *config.Config, group string) {
	tgMu.Lock()
	defer tgMu.Unlock()
	resetOrdinaryReadConfig("")
	BotPoolMu.Lock()
	defer BotPoolMu.Unlock()
	if cfg != nil {
		cfg.LogGroupID = group
	}
}

type ordinaryReadScope struct {
	key     ordinaryScopeKey
	mainAPI *tg.Client
	apis    []*tg.Client // immutable snapshot of eligible APIs, never global fallback
}

func (s *ordinaryReadScope) matches(config *ordinaryReadConfig, identity *storageIdentity, ready bool) bool {
	return s != nil && ready && s.key.config != nil && s.key.identity != nil && s.key.config == config && s.key.identity == identity
}
func (s *ordinaryReadScope) still() bool {
	return s.matches(ordinaryReadConfiguration.Load(), mainStorageIdentity.Load(), IsAuthorized() && IsRunning() && IsSystemReady())
}
func (s *ordinaryReadScope) contains(api *tg.Client) bool {
	if s == nil || api == nil {
		return false
	}
	if api == s.mainAPI {
		return true
	}
	for _, v := range s.apis {
		if v == api {
			return true
		}
	}
	return false
}
func (s *ordinaryReadScope) nextAPI() *tg.Client {
	if !s.still() || len(s.apis) == 0 {
		return nil
	}
	idx := atomic.AddUint32(&botCounter, 1) % uint32(len(s.apis))
	return s.apis[idx]
}
func bindOrdinaryReadScope(cfg *config.Config) (*ordinaryReadScope, error) {
	tgMu.Lock()
	defer tgMu.Unlock()
	BotPoolMu.RLock()
	defer BotPoolMu.RUnlock()
	generation := ordinaryReadConfiguration.Load()
	identity := mainStorageIdentity.Load()
	if cfg == nil || AppConfig == nil || generation == nil || identity == nil || identity.client == nil || identity.client != Client || identity.userID <= 0 || !IsAuthorized() || !IsRunning() || !IsSystemReady() {
		return nil, errOrdinaryScopeChanged
	}
	peer, ok := parseOrdinaryPeer(generation.group, identity.userID)
	requested, ok2 := parseOrdinaryPeer(cfg.LogGroupID, identity.userID)
	active, ok3 := parseOrdinaryPeer(AppConfig.LogGroupID, identity.userID)
	if !ok || !ok2 || !ok3 || peer != requested || peer != active {
		return nil, errOrdinaryScopeChanged
	}
	main := identity.client.API()
	scope := &ordinaryReadScope{key: ordinaryScopeKey{generation, identity, peer}, mainAPI: main}
	now := time.Now()
	if peer.kind == "self" || peer.kind == "user" {
		// Private chats belong to the verified main account, not bot sessions.
		scope.apis = []*tg.Client{main}
	} else {
		if now.After(UserbotCooldownUntil) {
			scope.apis = append(scope.apis, main)
		}
		for _, bot := range BotPool {
			if bot.Client != nil && !bot.Deleted && now.After(bot.CooldownUntil) {
				scope.apis = append(scope.apis, bot.Client.API())
			}
		}
		if len(scope.apis) == 0 {
			scope.apis = append(scope.apis, main)
		}
	}
	ordinaryLocations.activate(scope.key)
	return scope, nil
}

// Refuse an unrelated or ambiguous response even if Telegram returns media.
// Existing ordinary storage can legitimately contain bot-authored objects;
// author identity is not assumed here, unlike the dedicated Base64 vault.
func exactOrdinaryReadMessage(msgs tg.MessageClassArray, expected ordinaryPeer, id int) (*tg.Message, error) {
	var found *tg.Message
	count := 0
	for _, entry := range msgs {
		switch m := entry.(type) {
		case *tg.Message:
			if m != nil && m.ID == id {
				count++
				found = m
			}
		case *tg.MessageEmpty:
			if m != nil && m.ID == id {
				count++
			}
		case *tg.MessageService:
			if m != nil && m.ID == id {
				count++
			}
		}
	}
	if count == 0 {
		return nil, errors.New("message not found")
	}
	if count != 1 || found == nil || !expected.matchesMessage(found.PeerID) {
		return nil, errors.New("message_peer_mismatch")
	}
	if found.Media == nil {
		return nil, errors.New("message has no media")
	}
	return found, nil
}
