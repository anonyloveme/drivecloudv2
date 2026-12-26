package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path"
	"strings"
	"sync"

	"telecloud/database"
)

type driveFileJob struct {
	file     drivePlanFile
	parent   string
	parentID int64
}

// V1 interleaved all folders and processed at most 3 import workers, further
// restricted by Telegram upload concurrency. Name claims are made in plan
// order BEFORE shuffle so processing order cannot steal another planned name.
func driveImportConcurrency(configured int) int {
	if configured > 0 && configured < 3 {
		return configured
	}
	return 3
}

type driveNameClaims map[string]map[string]bool

func (c driveNameClaims) choose(parent, name, conflict string, exists func(string) (bool, error)) (string, bool, error) {
	claims := c[parent]
	if claims == nil {
		claims = map[string]bool{}
		c[parent] = claims
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i <= 1000; i++ {
		candidate := name
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		occupied, err := exists(candidate)
		if err != nil {
			return "", false, err
		}
		if !occupied && !claims[candidate] {
			claims[candidate] = true
			return candidate, false, nil
		}
		if conflict == "skip" {
			return "", true, nil
		}
	}
	return "", false, errors.New("drive_name_capacity")
}

func driveClaimFilename(q database.Queryer, claims driveNameClaims, parent, name, owner, conflict string) (string, bool, error) {
	return claims.choose(parent, name, conflict, func(candidate string) (bool, error) {
		var id int
		err := q.Get(&id, "SELECT id FROM files WHERE path=? AND filename=? AND owner=? AND deleted_at IS NULL LIMIT 1", parent, candidate, owner)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return err == nil, err
	})
}

type driveFileResult int

const (
	driveFileImported driveFileResult = iota
	driveFileSkipped
	driveFileFailed
	driveFileGrantChanged
	driveFileZeroUnsupported
)

// Orthogonal flag: a transfer may have committed successfully while temporary
// cleanup remains pending. An accurate disk-free check accounts the retained
// file rather than treating a cleanup warning as a failed file transfer.
const driveFileCleanupPending driveFileResult = 1 << 7

func cleanupDriveTemp(pathname string) bool {
	if pathname == "" {
		return true
	}
	_ = os.Remove(pathname)
	_, err := os.Lstat(pathname)
	return os.IsNotExist(err)
}

// Workers emit a single outcome. Only the coordinator mutates counters/meta
// and updates the UI. Revocation cancels all in-flight and queued children.
func runDriveFilePool(ctx context.Context, concurrency int, jobs []driveFileJob, process func(context.Context, driveFileJob) driveFileResult, result func(driveFileResult)) {
	if len(jobs) == 0 {
		return
	}
	concurrency = max(1, min(3, concurrency))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs = append([]driveFileJob(nil), jobs...)
	rand.Shuffle(len(jobs), func(i, j int) { jobs[i], jobs[j] = jobs[j], jobs[i] })
	queue := make(chan driveFileJob)
	results := make(chan driveFileResult, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < min(concurrency, len(jobs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range queue {
				if ctx.Err() != nil {
					return
				}
				out := process(ctx, job)
				if out&^driveFileCleanupPending == driveFileGrantChanged {
					cancel()
				}
				results <- out
			}
		}()
	}
	go func() {
		defer close(queue)
		for _, job := range jobs {
			select {
			case <-ctx.Done():
				return
			case queue <- job:
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()
	for out := range results {
		result(out)
	}
}

// A job reserves bytes BEFORE any network body is read. Unknown-length files
// reserve their bounded maximum; wait for outstanding reservations rather than
// incorrectly declaring the job exhausted. Count observed bytes of failed
// transfers as well. The downloader's one-byte overflow probe may fail a file,
// but cannot permit successful bytes above the job budget.
type driveByteBudget struct {
	mu              sync.Mutex
	remaining, held int64
	changed         chan struct{}
}

func newDriveByteBudget(limit int64) *driveByteBudget {
	return &driveByteBudget{remaining: limit, changed: make(chan struct{})}
}
func driveFileCap(f drivePlanFile) int64 {
	if f.Export != "" {
		return maxGDriveExportBytes
	}
	return maxGDriveFileBytes
}
func (b *driveByteBudget) reserve(ctx context.Context, f drivePlanFile) (int64, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		b.mu.Lock()
		need := min(driveFileCap(f), b.remaining)
		if f.Size >= 0 {
			need = f.Size
		}
		if need < 0 || need > b.remaining || need > driveFileCap(f) || (f.Size < 0 && need == 0) {
			b.mu.Unlock()
			return 0, errors.New("drive_job_size_limit")
		}
		if need <= b.remaining-b.held {
			b.held += need
			b.mu.Unlock()
			return need, nil
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-changed:
		}
	}
}
func (b *driveByteBudget) finish(reserved, observed int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.held -= reserved
	ok := observed >= 0 && observed <= reserved && observed <= b.remaining
	b.remaining = max(0, b.remaining-max(0, observed))
	close(b.changed)
	b.changed = make(chan struct{})
	return ok
}

// Across both admitted imports, bound staging temp bytes and leave free-space
// headroom. Reserve conservatively (including the bounded one-byte overrun
// probe) before downloading. After attempted cleanup, release the logical
// reservation; any retained file remains charged by actual free-space checks.
const driveGlobalTempLimit int64 = 64 << 30
const driveTempHeadroom int64 = 2 << 30

type driveTempBudget struct {
	mu      sync.Mutex
	held    int64
	changed chan struct{}
}

var driveTempReservations = &driveTempBudget{changed: make(chan struct{})}

func (b *driveTempBudget) take(ctx context.Context, bytes int64, free func() (int64, error)) (func(), error) {
	amount := bytes + 1
	if bytes < 0 || amount > driveGlobalTempLimit {
		return nil, errors.New("drive_temp_limit")
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.mu.Lock()
		available, err := free()
		if err != nil {
			b.mu.Unlock()
			return nil, errors.New("drive_temp_unavailable")
		}
		if amount <= driveGlobalTempLimit-b.held && amount <= available-driveTempHeadroom-b.held {
			b.held += amount
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					b.held -= amount
					close(b.changed)
					b.changed = make(chan struct{})
				})
			}, nil
		}
		if b.held == 0 {
			b.mu.Unlock()
			return nil, errors.New("drive_temp_space_limit")
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
