//go:build linux

package hosttransition

// Stage B protected observation foundation. No export or startup integration.
// Successful return only means stable protected byte/stat comparisons, NOT
// actual historical authority. Signed package/member crypto and actual V3
// historical proof must still be composed by a neutral trusted verifier.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	up "telecloud/updater"
)

const normalSocketPath = "/run/drivecloud-updater/control.sock"
const policyPath = "/etc/drivecloud-updater/policy.json"
const base2SignedRoot = "/var/lib/drivecloud-bootstrap-operator/forward-2.0.2-signed-input"

type protectedObservation struct {
	files                             []*protectedFile
	old                               oldReceipt
	completion                        completionReceipt
	restore                           restoreIntent
	oldRaw, completionRaw, restoreRaw []byte
	observedUnix                      int64
}

func (o *protectedObservation) Close() {
	for i := len(o.files) - 1; i >= 0; i-- {
		_ = o.files[i].Close()
	}
	o.files = nil
}
func (o *protectedObservation) stable() bool {
	if o == nil || len(o.files) == 0 {
		return false
	}
	for _, p := range o.files {
		if !p.stable() {
			return false
		}
	}
	return true
}
func (o *protectedObservation) open(path string) (*protectedFile, error) {
	for _, p := range o.files {
		if p.path == path {
			return nil, errRefused
		}
	}
	p, e := openFixed(path)
	if e != nil {
		return nil, e
	}
	o.files = append(o.files, p)
	return p, nil
}
func (o *protectedObservation) small(path string) ([]byte, error) {
	p, e := o.open(path)
	if e != nil {
		return nil, e
	}
	return p.readSmall()
}
func (o *protectedObservation) exactHash(path, expected string, bytes int64) error {
	if !nonzeroHex(expected, 32) {
		return errRefused
	}
	p, e := o.open(path)
	if e != nil {
		return e
	}
	if bytes > 0 && p.pin.size != bytes {
		return errRefused
	}
	h, e := p.digest()
	if e != nil || h != expected {
		return errRefused
	}
	return nil
}

// Pure shape relationship. Does NOT authenticate historical existence; a later
// protected V3 anchor verifier and raw per-phase journals remain mandatory.
func matchObservationRecords(oldRaw, completionRaw, restoreRaw []byte, now time.Time) (oldReceipt, completionReceipt, restoreIntent, error) {
	var a oldReceipt
	var b completionReceipt
	var c restoreIntent
	old, e := decodeOld(oldRaw)
	if e != nil {
		return a, b, c, e
	}
	rec, e := decodeCompletion(completionRaw)
	if e != nil {
		return a, b, c, e
	}
	if rec.OldReceiptSHA != sha(oldRaw) || rec.PriorStageSHA != old.PriorStageSHA || rec.PriorActivationSHA != old.PriorActivationSHA ||
		rec.Previous != old.Current || rec.OldInstalled != old.Installed || rec.HistoricalAuthSocket != old.AuthSocket ||
		rec.HistoricalNormalSocket != old.NormalSocket || rec.ObservedOldUnix != old.Unix || rec.CommittedUnix > now.Unix() {
		return a, b, c, errRefused
	}
	intent, e := decodeRestore(restoreRaw, rec, sha(completionRaw))
	if e != nil || intent.Unix > now.Unix() {
		return a, b, c, errRefused
	}
	return old, rec, intent, nil
}
func readBoundedProc(path string, max int64) ([]byte, error) {
	if max < 1 || (path != "/proc/sys/kernel/random/boot_id" && path != "/proc/1/net/unix" && path != "/proc/1/comm" && path != "/proc/1/stat") {
		return nil, errRefused
	}
	probe, e := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, errRefused
	}
	defer unix.Close(probe)
	var a, b unix.Stat_t
	if !procFS(probe, unix.PROC_SUPER_MAGIC) || unix.Fstat(probe, &a) != nil || a.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errRefused
	}
	proc, e := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, errRefused
	}
	defer unix.Close(proc)
	if !procFS(proc, unix.PROC_SUPER_MAGIC) {
		return nil, errRefused
	}
	fd, e := unix.Openat(proc, strconv.Itoa(probe), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, errRefused
	}
	f := os.NewFile(uintptr(fd), "pinned-proc-evidence")
	defer f.Close()
	if !procFS(fd, unix.PROC_SUPER_MAGIC) || unix.Fstat(fd, &b) != nil || !sameObject(a, b) {
		return nil, errRefused
	}
	raw, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil || int64(len(raw)) > max || unix.Lstat(path, &b) != nil || !sameObject(a, b) {
		return nil, errRefused
	}
	return raw, nil
}
func actualBootMatches(want string) bool {
	if !bootUUID(want) {
		return false
	}
	b, e := readBoundedProc("/proc/sys/kernel/random/boot_id", 64)
	return e == nil && string(b) == want+"\n"
}

// Same actual listener selection semantics as stock actualSocket. Ignore
// accepted rows with same path; require one actual listening AF_UNIX stream.
func listenerRowsMatch(raw []byte, path string, kernelInode uint64) bool {
	if path == "" || kernelInode == 0 || len(raw) > 4<<20 {
		return false
	}
	matches := 0
	for _, l := range strings.Split(string(raw), "\n") {
		x := strings.Fields(l)
		if len(x) == 8 && x[7] == path && x[3] == "00010000" && x[4] == "0001" && x[5] == "01" {
			n, e := strconv.ParseUint(x[6], 10, 64)
			if e != nil || n != kernelInode {
				return false
			}
			matches++
		}
	}
	return matches == 1
}

// Bound cumulative directory entries before allocation/sorting the whole PID1
// fd table. The visitor is private, only for one read-only pass. Exceeding
// the hard cap or any uncertain read refuses, never truncates to success.
const maxPID1FDEntries = 8192
const fdReadBatch = 128

func boundedDirectory(path string, limit, batch int, visit func(os.DirEntry) bool) bool {
	if limit < 1 || batch < 1 || batch > fdReadBatch || visit == nil {
		return false
	}
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	seen := 0
	for {
		n := batch
		if rest := limit - seen + 1; rest < n {
			n = rest
		}
		entries, e := f.ReadDir(n)
		if len(entries) > limit-seen {
			return false
		}
		for _, entry := range entries {
			seen++
			if !visit(entry) {
				return false
			}
		}
		if e == io.EOF {
			return true
		}
		if e != nil || len(entries) == 0 {
			return false
		}
	}
}

// Only reads kernel socket/listener metadata. This is a generation check, not
// a claim of no queued connections or activation exclusion.
func actualListenerMatches(v [4]uint64) bool {
	if !completeTuple(v) {
		return false
	}
	const mode = syscall.S_IFSOCK | 0660
	var s, t syscall.Stat_t
	if syscall.Lstat(normalSocketPath, &s) != nil || s.Mode&0177777 != mode ||
		s.Uid != 0 || s.Gid != 65532 || s.Nlink != 1 || uint64(s.Dev) != v[0] || s.Ino != v[1] {
		return false
	}
	raw, e := readBoundedProc("/proc/1/net/unix", 4<<20)
	if e != nil || !listenerRowsMatch(raw, normalSocketPath, v[3]) {
		return false
	}
	fdfd, e := unix.Open("/proc/1/fd", unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	defer unix.Close(fdfd)
	var fdDirA, fdDirB unix.Stat_t
	if !procFS(fdfd, unix.PROC_SUPER_MAGIC) || unix.Fstat(fdfd, &fdDirA) != nil {
		return false
	}
	want := "socket:[" + strconv.FormatUint(v[3], 10) + "]"
	held := 0
	ok := boundedDirectory("/proc/1/fd", maxPID1FDEntries, fdReadBatch, func(entry os.DirEntry) bool {
		q := filepath.Join("/proc/1/fd", entry.Name())
		link, e := os.Readlink(q)
		if os.IsNotExist(e) {
			return true
		}
		if e != nil {
			return false
		}
		if link != want {
			return true
		}
		var k syscall.Stat_t
		if syscall.Stat(q, &k) != nil || k.Mode&syscall.S_IFMT != syscall.S_IFSOCK || uint64(k.Dev) != v[2] || k.Ino != v[3] {
			return false
		}
		if again, e := os.Readlink(q); e != nil || again != want {
			return false
		}
		held++
		return true
	})
	return ok && held == 1 && unix.Lstat("/proc/1/fd", &fdDirB) == nil && sameObject(fdDirA, fdDirB) && syscall.Lstat(normalSocketPath, &t) == nil && s.Dev == t.Dev && s.Ino == t.Ino && s.Ctim == t.Ctim && s.Mode == t.Mode && s.Uid == t.Uid && s.Gid == t.Gid && s.Nlink == t.Nlink
}

// /proc/self/exe is the sole intentional kernel symlink here; no caller path.
// Compare the actual executing inode to the protected live installed path,
// then full hash/fstat and a second kernel exe read. This proves only that
// current process matches the local receipt/member record; signed outer pack
// authenticity and protected historical authority are separately required.
func ownExecutableMatches(live *protectedFile, r fileRecord) bool {
	return executingImageMatches("/proc/self/exe", live, r)
}
func executingImageMatches(path string, live *protectedFile, r fileRecord) bool {
	if live == nil || !live.matchFile(r) || live.path != memberPaths[0] {
		return false
	}
	probe, e := syscall.Open(path, linuxOPath|syscall.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	defer syscall.Close(probe)
	a, e := fdStamp(probe)
	if e != nil || a != live.pin {
		return false
	}
	fd, e := dataFromRegularPathPin(probe, a)
	if e != nil {
		return false
	}
	self := os.NewFile(uintptr(fd), "own-pinned-executable")
	defer self.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.NewSectionReader(self, 0, a.size))
	if e != nil || n != a.size || hex.EncodeToString(h.Sum(nil)) != r.SHA {
		return false
	}
	b, e := fdStamp(int(self.Fd()))
	if e != nil || b != a {
		return false
	}
	check, e := syscall.Open(path, linuxOPath|syscall.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	c, e := fdStamp(check)
	ce := syscall.Close(check)
	return e == nil && ce == nil && c == a && live.stable()
}

// PRIVATE loader, never called by current stock entry points. It checks fixed
// protected paths, real policy value, exact canonical receipt/intent shape and
// all local digests/identities incl boot/listener/own exe. Does not construct a
// historicalAnchor, verify actual V3 enrollment history or call startup.Open.
// It does not read credentials or user database contents. Signed outer files
// hashed sequentially on retained descriptors so no simultaneous 300MB heap.
func openFixedObservation() (*protectedObservation, error) {
	return openFixedObservationMode(context.Background(), nil)
}
func openFixedObservationMode(ctx context.Context, subject *operatorSupervisor) (result *protectedObservation, err error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || runtime.GOARCH != "arm64" {
		return nil, errRefused
	}
	o := &protectedObservation{observedUnix: time.Now().Unix()}
	defer func() {
		if err != nil {
			o.Close()
		}
	}()
	polRaw, e := o.small(policyPath)
	if e != nil {
		return nil, e
	}
	pol, e := up.DecodePolicy(polRaw)
	if e != nil || !matchesActualPolicy(pol) {
		return nil, errRefused
	}
	o.oldRaw, e = o.small(oldReceiptPath)
	if e != nil {
		return nil, e
	}
	o.completionRaw, e = o.small(completedReceiptPath)
	if e != nil {
		return nil, e
	}
	o.restoreRaw, e = o.small(restoreIntentPath)
	if e != nil {
		return nil, e
	}
	o.old, o.completion, o.restore, e = matchObservationRecords(o.oldRaw, o.completionRaw, o.restoreRaw, time.Unix(o.observedUnix, 0))
	if e != nil {
		return nil, e
	}
	if !actualBootMatches(o.completion.BootID) || !actualListenerMatches(o.completion.LiveNormal.Tuple) {
		return nil, errRefused
	}
	for _, q := range []struct {
		path, sha string
		bytes     int64
	}{
		{base2SignedRoot + "/envelope.json", base2EnvelopeSHA, 1130}, {base2SignedRoot + "/telecloud", base2().ArtifactSHA256, base2().ArtifactBytes},
		{oldSignedRoot + "/envelope.json", oldEnvelopeSHA, 966}, {oldSignedRoot + "/telecloud", host7().ArtifactSHA256, host7().ArtifactBytes},
		{newSignedRoot + "/envelope.json", o.completion.Current.EnvelopeSHA, 0}, {newSignedRoot + "/telecloud", o.completion.Current.ArtifactSHA, o.completion.Current.ArtifactBytes},
	} {
		if e = o.exactHash(q.path, q.sha, q.bytes); e != nil {
			return nil, e
		}
	}
	archive, e := o.open(archivePath)
	if e != nil || !archive.matchFile(o.completion.Archive) {
		return nil, errRefused
	}
	var live *protectedFile
	for i, path := range memberPaths {
		p, e := o.open(path)
		if e != nil || !p.matchFile(o.completion.Installed[i]) {
			return nil, errRefused
		}
		if i == 0 {
			live = p
		}
	}
	imageOK := false
	if subject == nil {
		imageOK = ownExecutableMatches(live, o.completion.Installed[0])
	} else {
		imageOK = subject.executableMatches(ctx, live, o.completion.Installed[0])
	}
	if !imageOK ||
		!actualBootMatches(o.completion.BootID) || !actualListenerMatches(o.completion.LiveNormal.Tuple) || !o.stable() {
		return nil, errRefused
	}
	// STILL only protected observation. Stage B has no minting path for
	// historicalAnchor/committedEvidence or lifecycle HostAuthority.
	return o, nil
}
