package api

import (
	"errors"
	"io"
	"sync"
	"time"
)

// Production callers pass tgclient.ArchiveCacheIdentity, an opaque token of
// the authorized file and currently verified storage generation. The cache
// never grants authorization by itself.
type archiveCacheScope interface {
	Current() bool
	Cacheable() bool
	CacheKey() string
}

var errArchiveScopeChanged = errors.New("storage_scope_changed")

func archiveCurrent(scope archiveCacheScope) bool { return scope != nil && scope.Current() }
func archiveCacheKey(scope archiveCacheScope) string {
	if !archiveCurrent(scope) || !scope.Cacheable() {
		return ""
	}
	return scope.CacheKey()
}

type archiveScopedWriter struct {
	w     io.Writer
	scope archiveCacheScope
}

func (w archiveScopedWriter) Write(p []byte) (int, error) {
	if !archiveCurrent(w.scope) {
		return 0, errArchiveScopeChanged
	}
	return w.w.Write(p)
}

type zipResourceCacheEntry struct {
	data         []byte
	mimeType     string
	lastAccessed time.Time
	scope        archiveCacheScope
}

var (
	zipResourceCache      = make(map[string]*zipResourceCacheEntry)
	zipResourceCacheMutex sync.Mutex
	maxTotalCacheSize     = int64(40 * 1024 * 1024)
	currentCacheSize      = int64(0)
)

func pruneZipResourcesLocked(now time.Time) {
	for key, entry := range zipResourceCache {
		if entry == nil || !archiveCurrent(entry.scope) || now.Sub(entry.lastAccessed) > 10*time.Minute {
			if entry != nil {
				currentCacheSize -= int64(len(entry.data))
			}
			delete(zipResourceCache, key)
		}
	}
}
func init() {
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		for now := range ticker.C {
			zipResourceCacheMutex.Lock()
			pruneZipResourcesLocked(now)
			zipResourceCacheMutex.Unlock()
		}
	}()
}
func getCachedZipResource(scope archiveCacheScope, path string) ([]byte, string, bool) {
	key := archiveCacheKey(scope)
	zipResourceCacheMutex.Lock()
	defer zipResourceCacheMutex.Unlock()
	pruneZipResourcesLocked(time.Now())
	if key == "" || !archiveCurrent(scope) {
		return nil, "", false
	}
	// Exact archive entry names: case-distinct ZIP entries may differ.
	entry, ok := zipResourceCache[key+":"+path]
	if !ok || entry == nil || !archiveCurrent(entry.scope) {
		return nil, "", false
	}
	entry.lastAccessed = time.Now()
	return entry.data, entry.mimeType, true
}
func setCachedZipResource(scope archiveCacheScope, path string, data []byte, mimeType string) {
	if len(data) > 2*1024*1024 {
		return
	}
	key := archiveCacheKey(scope)
	zipResourceCacheMutex.Lock()
	defer zipResourceCacheMutex.Unlock()
	pruneZipResourcesLocked(time.Now())
	if key == "" || !archiveCurrent(scope) {
		return
	}
	key += ":" + path
	if old, found := zipResourceCache[key]; found {
		currentCacheSize -= int64(len(old.data))
		delete(zipResourceCache, key)
	}
	dataSize := int64(len(data))
	for currentCacheSize+dataSize > maxTotalCacheSize && len(zipResourceCache) > 0 {
		var oldest string
		var when time.Time
		for k, v := range zipResourceCache {
			if oldest == "" || v.lastAccessed.Before(when) {
				oldest = k
				when = v.lastAccessed
			}
		}
		if oldest == "" {
			break
		}
		currentCacheSize -= int64(len(zipResourceCache[oldest].data))
		delete(zipResourceCache, oldest)
	}
	if currentCacheSize+dataSize <= maxTotalCacheSize && archiveCurrent(scope) {
		zipResourceCache[key] = &zipResourceCacheEntry{data: data, mimeType: mimeType, lastAccessed: time.Now(), scope: scope}
		currentCacheSize += dataSize
	}
}
