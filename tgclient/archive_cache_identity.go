package tgclient

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"telecloud/config"
	"telecloud/database"
)

// ArchiveCacheIdentity is an opaque, comparable runtime-only token. It does
// not expose a Telegram peer, account, message or raw owner to API responses.
// Cached archive data is valid only for this exact verified read generation
// and the authorized Drive file reference, never historical unbound rows.
type ArchiveCacheIdentity struct {
	scope             ordinaryScopeKey
	owner             string
	fileID, messageID int
	size              int64
}

func archiveIdentity(scope *ordinaryReadScope, owner string, fileID, messageID int, size int64) ArchiveCacheIdentity {
	return ArchiveCacheIdentity{scope: scope.key, owner: owner, fileID: fileID, messageID: messageID, size: size}
}
func archiveIdentityForFile(scope *ordinaryReadScope, file database.File) ArchiveCacheIdentity {
	mid := 0
	if file.MessageID != nil {
		mid = *file.MessageID
	}
	return archiveIdentity(scope, file.Owner, file.ID, mid, file.Size)
}

func (i ArchiveCacheIdentity) Current() bool {
	return i.owner != "" && i.fileID > 0 && i.size >= 0 && i.scope.config != nil && i.scope.identity != nil &&
		i.scope.config == ordinaryReadConfiguration.Load() && i.scope.identity == mainStorageIdentity.Load() &&
		IsAuthorized() && IsRunning() && IsSystemReady()
}
func (i ArchiveCacheIdentity) Cacheable() bool {
	// Legacy multipart rows without a verified first message reference can
	// still use scoped readers, but are not eligible for archive byte caches.
	return i.messageID > 0 && i.Current()
}

// Used only as an internal cache/singleflight key; never serialize to a client.
func (i ArchiveCacheIdentity) CacheKey() string {
	if !i.Cacheable() {
		return ""
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("archive-v2|%p|%p|%s|%d|%q|%d|%d|%d", i.scope.config, i.scope.identity, i.scope.peer.kind, i.scope.peer.id, i.owner, i.fileID, i.messageID, i.size)))
	return hex.EncodeToString(h[:])
}

// Called only after the API has resolved/authorized this exact file. Cache
// hits still require a currently verified storage generation, even offline.
func CaptureArchiveIdentity(cfg *config.Config, file database.File) (ArchiveCacheIdentity, error) {
	if file.ID <= 0 || file.Owner == "" || file.IsFolder || file.DeletedAt != nil || file.Size < 0 {
		return ArchiveCacheIdentity{}, errOrdinaryScopeChanged
	}
	scope, e := bindOrdinaryReadScope(cfg)
	if e != nil {
		return ArchiveCacheIdentity{}, e
	}
	return archiveIdentityForFile(scope, file), nil
}

// Bind cache population to the exact reader used, rather than re-capturing a
// potentially different storage generation after performing the read.
func ArchiveIdentityOf(reader io.ReadSeekCloser) (ArchiveCacheIdentity, bool) {
	var identity ArchiveCacheIdentity
	switch r := reader.(type) {
	case *tgFileReader:
		if r != nil {
			identity = r.archiveIdentity
		}
	case *multiPartReader:
		if r != nil {
			identity = r.archiveIdentity
		}
	}
	return identity, identity.Current()
}
