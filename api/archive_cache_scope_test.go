package api

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type syntheticArchiveScope struct {
	key       string
	valid     atomic.Bool
	cacheable bool
}

func newSyntheticArchiveScope(key string) *syntheticArchiveScope {
	s := &syntheticArchiveScope{key: key, cacheable: true}
	s.valid.Store(true)
	return s
}
func (s *syntheticArchiveScope) Current() bool    { return s.valid.Load() }
func (s *syntheticArchiveScope) Cacheable() bool  { return s.cacheable && s.Current() }
func (s *syntheticArchiveScope) CacheKey() string { return s.key }

func TestArchiveResourceScopedCacheAndCaseIsolation(t *testing.T) {
	zipResourceCacheMutex.Lock()
	old, oldSize := zipResourceCache, currentCacheSize
	zipResourceCache = make(map[string]*zipResourceCacheEntry)
	currentCacheSize = 0
	zipResourceCacheMutex.Unlock()
	t.Cleanup(func() {
		zipResourceCacheMutex.Lock()
		zipResourceCache = old
		currentCacheSize = oldSize
		zipResourceCacheMutex.Unlock()
	})
	a, b := newSyntheticArchiveScope("generation-a/owner-a/file-1"), newSyntheticArchiveScope("generation-b/owner-a/file-1")
	otherOwner := newSyntheticArchiveScope("generation-a/owner-b/file-1")
	setCachedZipResource(a, "Page.JPG", []byte("one"), "image/jpeg")
	setCachedZipResource(a, "page.jpg", []byte("two"), "image/jpeg")
	for path, want := range map[string]string{"Page.JPG": "one", "page.jpg": "two"} {
		v, _, ok := getCachedZipResource(a, path)
		if !ok || string(v) != want {
			t.Fatal("case-distinct archive resources collided")
		}
	}
	for _, scope := range []*syntheticArchiveScope{b, otherOwner} {
		if _, _, ok := getCachedZipResource(scope, "Page.JPG"); ok {
			t.Fatal("archive resource crossed scope/owner")
		}
	}
	a.valid.Store(false)
	if _, _, ok := getCachedZipResource(a, "Page.JPG"); ok {
		t.Fatal("stale archive resource returned")
	}
	setCachedZipResource(a, "Page.JPG", []byte("late"), "image/jpeg")
	setCachedZipResource(b, "Page.JPG", []byte("fresh"), "image/jpeg")
	v, _, ok := getCachedZipResource(b, "Page.JPG")
	if !ok || string(v) != "fresh" {
		t.Fatal("fresh scope cache failed")
	}
	zipResourceCacheMutex.Lock()
	defer zipResourceCacheMutex.Unlock()
	if len(zipResourceCache) != 1 || currentCacheSize != 5 {
		t.Fatal("stale archive resources retained or accounting wrong")
	}
}

type testArchiveReader struct{ *bytes.Reader }

func (testArchiveReader) Close() error { return nil }

type blockingZipReader struct {
	*bytes.Reader
	calls            atomic.Int32
	entered, release chan struct{}
}

func (r *blockingZipReader) ReadAt(p []byte, off int64) (int, error) {
	if r.calls.Add(1) == 2 {
		close(r.entered)
		<-r.release
	}
	return r.Reader.ReadAt(p, off)
}
func TestArchiveMetadataScopedReadAndLatePopulation(t *testing.T) {
	zipMetadataCacheMutex.Lock()
	old := zipMetadataCache
	zipMetadataCache = make(map[string]*zipMetadataCacheEntry)
	zipMetadataCacheMutex.Unlock()
	t.Cleanup(func() { zipMetadataCacheMutex.Lock(); zipMetadataCache = old; zipMetadataCacheMutex.Unlock() })
	a, b := newSyntheticArchiveScope("scope-a-file-1"), newSyntheticArchiveScope("scope-b-file-1")
	zipMetadataCacheMutex.Lock()
	putZipMetadataLocked(a.CacheKey(), &zipMetadataCacheEntry{scope: a, fileSize: 10, cdOffset: 6, cacheData: []byte("CDEF"), lastAccessed: time.Now()})
	zipMetadataCacheMutex.Unlock()
	r := &readerAt{rs: testArchiveReader{bytes.NewReader([]byte("0123456789"))}, scope: a, fileSize: 10}
	p := make([]byte, 2)
	if n, e := r.ReadAt(p, 6); n != 2 || e != nil || string(p) != "CD" {
		t.Fatal("current metadata cache miss", e)
	}
	r2 := &readerAt{rs: testArchiveReader{bytes.NewReader([]byte("0123456789"))}, scope: b, fileSize: 10}
	if n, e := r2.ReadAt(p, 6); n != 2 || e != nil || string(p) != "67" {
		t.Fatal("metadata leaked across scope", e)
	}
	a.valid.Store(false)
	if n, e := r.ReadAt(p, 6); n != 0 || !errors.Is(e, errArchiveScopeChanged) {
		t.Fatal("stale central directory returned")
	}
	if getZipMetadata(a) != nil {
		t.Fatal("stale metadata cache still accessible")
	}
	// Populate a genuine synthetic ZIP directory while the scope switches.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	f, e := zw.CreateHeader(&zip.FileHeader{Name: "fixture.txt", Method: zip.Store})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write(bytes.Repeat([]byte("x"), 2048)); e != nil {
		t.Fatal(e)
	}
	if e = zw.Close(); e != nil {
		t.Fatal(e)
	}
	late := newSyntheticArchiveScope("scope-late-file-2")
	br := &blockingZipReader{Reader: bytes.NewReader(zb.Bytes()), entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() { ensureZipMetadataCached(late, int64(zb.Len()), br); close(done) }()
	select {
	case <-br.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("metadata fetch did not reach blocking read")
	}
	late.valid.Store(false)
	close(br.release)
	<-done
	zipMetadataCacheMutex.Lock()
	defer zipMetadataCacheMutex.Unlock()
	if _, ok := zipMetadataCache[late.CacheKey()]; ok {
		t.Fatal("late stale directory populated cache")
	}
}
func TestArchiveStaleWriterRefusesBufferedBytes(t *testing.T) {
	scope := newSyntheticArchiveScope("stale")
	scope.valid.Store(false)
	var b bytes.Buffer
	w := archiveScopedWriter{&b, scope}
	if n, e := w.Write([]byte("old")); n != 0 || !errors.Is(e, errArchiveScopeChanged) || b.Len() != 0 {
		t.Fatal("stale archive bytes written")
	}
}

func TestArchivePrivateScopeOfflineNoStoreAndVersionedSandbox(t *testing.T) {
	initShareScopeTestDB(t)
	msg := 123
	cbz := addShareScopeFixture(t, "fixture.cbz", "/", "alice", false, 10, &msg, nil)
	epub := addShareScopeFixture(t, "fixture.epub", "/", "alice", false, 10, &msg, nil)
	h := &Handler{}
	r := gin.New()
	r.Use(securityHeadersMiddleware())
	r.GET("/api/files/:id/cbz/page", func(c *gin.Context) { c.Set("username", "alice"); h.serveComicPage(c, false) })
	r.GET("/api/files/:id/epub/resource-v2/*path", func(c *gin.Context) { c.Set("username", "alice"); h.serveEpubResource(c, false) })
	for _, uri := range []string{"/api/files/" + strconv.Itoa(cbz) + "/cbz/page?path=page.jpg", "/api/files/" + strconv.Itoa(epub) + "/epub/resource-v2/chapter.xhtml"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, uri, nil))
		if w.Code != 503 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("archive offline/sandbox status=%d", w.Code)
		}
	}
}

func TestArchiveMetadataCacheTotalBudget(t *testing.T) {
	zipMetadataCacheMutex.Lock()
	old := zipMetadataCache
	zipMetadataCache = make(map[string]*zipMetadataCacheEntry)
	defer func() { zipMetadataCache = old; zipMetadataCacheMutex.Unlock() }()
	// Reuse one 10 MiB backing buffer: verify logical cache accounting without
	// allocating five separate full-size objects on the user's running PC.
	data := make([]byte, 10*1024*1024)
	now := time.Now()
	for i := 0; i < 5; i++ {
		key := "fixture-" + strconv.Itoa(i)
		scope := newSyntheticArchiveScope(key)
		putZipMetadataLocked(key, &zipMetadataCacheEntry{scope: scope, cacheData: data, lastAccessed: now.Add(time.Duration(i) * time.Second)})
	}
	total := 0
	for _, entry := range zipMetadataCache {
		total += len(entry.cacheData)
	}
	if len(zipMetadataCache) != 4 || total > maxZipMetadataCacheBytes || zipMetadataCache["fixture-0"] != nil {
		t.Fatal("metadata cache exceeded bounded LRU budget")
	}
}
