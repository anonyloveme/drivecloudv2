package tgclient

import (
	"sync/atomic"
	"testing"

	"telecloud/database"
)

func TestArchiveIdentityGenerationFileOwnerMessageAndSize(t *testing.T) {
	// Isolated package test, no Telegram client/session or real storage.
	prevConfig, prevIdentity := ordinaryReadConfiguration.Load(), mainStorageIdentity.Load()
	prevA, prevR, prevS := atomic.LoadInt32(&mainAuthorized), atomic.LoadInt32(&mainRunning), atomic.LoadInt32(&systemReady)
	t.Cleanup(func() {
		ordinaryReadConfiguration.Store(prevConfig)
		mainStorageIdentity.Store(prevIdentity)
		atomic.StoreInt32(&mainAuthorized, prevA)
		atomic.StoreInt32(&mainRunning, prevR)
		atomic.StoreInt32(&systemReady, prevS)
	})
	conf := &ordinaryReadConfig{group: "-100123"}
	id := &storageIdentity{userID: 12}
	ordinaryReadConfiguration.Store(conf)
	mainStorageIdentity.Store(id)
	atomic.StoreInt32(&mainAuthorized, 1)
	atomic.StoreInt32(&mainRunning, 1)
	atomic.StoreInt32(&systemReady, 1)
	scope := &ordinaryReadScope{key: ordinaryScopeKey{conf, id, ordinaryPeer{"channel", 123}}}
	msg := 17
	file := database.File{ID: 1, Owner: "alice", MessageID: &msg, Size: 20}
	a := archiveIdentityForFile(scope, file)
	key := a.CacheKey()
	if !a.Current() || !a.Cacheable() || len(key) != 64 {
		t.Fatal("current opaque archive token invalid")
	}
	for _, x := range []ArchiveCacheIdentity{archiveIdentity(scope, "bob", 1, 17, 20), archiveIdentity(scope, "alice", 2, 17, 20), archiveIdentity(scope, "alice", 1, 18, 20), archiveIdentity(scope, "alice", 1, 17, 21)} {
		if !x.Cacheable() || x.CacheKey() == key || x == a {
			t.Fatal("archive reference collision")
		}
	}
	if got, ok := ArchiveIdentityOf(&tgFileReader{archiveIdentity: a}); !ok || got != a {
		t.Fatal("reader archive token mismatched")
	}
	legacy := archiveIdentity(scope, "alice", 1, 0, 20)
	if !legacy.Current() || legacy.Cacheable() || legacy.CacheKey() != "" {
		t.Fatal("unbound legacy part got cache permission")
	}
	newGen := &ordinaryReadConfig{group: "-100123"}
	newIdentity := &storageIdentity{userID: 12}
	ordinaryReadConfiguration.Store(newGen)
	mainStorageIdentity.Store(newIdentity)
	if a.Current() || a.Cacheable() || a.CacheKey() != "" {
		t.Fatal("old same-group/account generation still valid")
	}
	newScope := &ordinaryReadScope{key: ordinaryScopeKey{newGen, newIdentity, ordinaryPeer{"channel", 123}}}
	if newer := archiveIdentityForFile(newScope, file); !newer.Cacheable() || newer.CacheKey() == key {
		t.Fatal("new generation reused archive cache key")
	}
	if _, ok := ArchiveIdentityOf(&multiPartReader{archiveIdentity: a}); ok {
		t.Fatal("stale multipart archive token accepted")
	}
}
