//go:build linux

package hosttransition

import (
	"bytes"
	"context"
	"encoding/json"
	"golang.org/x/sys/unix"
	"io"
	"os/exec"
	"strconv"
	"strings"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	reviewedPrivilegesPath = newSignedRoot + "/drivecloud-privileges-v1.json"
	reviewedABIPath        = newSignedRoot + "/drivecloud-backup-abi-v1.json"
)

func readHeld(o *protectedObservation, path string) ([]byte, error) {
	p := fixedHeld(o, path)
	if p == nil {
		return nil, errRefused
	}
	return p.readSmall()
}

// Original root V3 genesis bytes were full-digest authenticated and later the
// stock lifecycle validates the complete canonical runtime profile, including
// real current app/data through Docker. Bind the actual historical D scan's
// original app2 lineage now without reading its database or credentials.
func matchHistoricalJournalGenesis(c *privateCandidate, f journalFrame) bool {
	if c == nil || c.observation == nil {
		return false
	}
	raw, e := readHeld(c.observation, stockForwardRuntimePath)
	if e != nil || sha(raw) != c.anchor.Record().GenesisRuntimeSHA {
		return false
	}
	var g struct {
		Format   int
		Identity tx.Identity
		Runtime  struct {
			Identity tx.Identity
			Run      struct{ CID string }
			Data     struct{ Dev, Ino uint64 }
			DB       struct{ Dev, Ino uint64 }
			Seen     struct{ CID, Process string }
		}
	}
	if json.Unmarshal(raw, &g) != nil || g.Format != 2 || g.Identity != base2() || g.Runtime.Identity != g.Identity {
		return false
	}
	v := f.Generation
	process := strings.SplitN(g.Runtime.Seen.Process, "/", 3)
	if len(process) != 3 || process[2] == "" {
		return false
	}
	pid, e := strconv.ParseUint(process[0], 10, 64)
	if e != nil {
		return false
	}
	ticks, e := strconv.ParseUint(process[1], 10, 64)
	if e != nil {
		return false
	}
	return g.Runtime.Run.CID == v.AppCID && g.Runtime.Seen.CID == v.AppCID &&
		pid == v.AppPID && ticks == v.AppStart &&
		[2]uint64{g.Runtime.Data.Dev, g.Runtime.Data.Ino} == v.AppData &&
		[2]uint64{g.Runtime.DB.Dev, g.Runtime.DB.Ino} == v.AppDB
}

func managerStartMatches(expected uint64) bool {
	b, e := readBoundedProc("/proc/1/stat", 8192)
	// PID 1 may legitimately be born in the zero boot-time clock tick.
	// Require the real field-22 value (including zero), exact PID, boot and
	// independent namespace/socket generation checks, never a sentinel.
	if e != nil || !bytes.HasPrefix(b, []byte("1 (")) {
		return false
	}
	i := bytes.LastIndex(b, []byte(") "))
	if i < 0 {
		return false
	}
	fields := strings.Fields(string(b[i+2:]))
	if len(fields) < 20 {
		return false
	}
	got, e := strconv.ParseUint(fields[19], 10, 64)
	return e == nil && fields[19] == strconv.FormatUint(got, 10) && got == expected
}
func journalNamespaceMatches(g *procGuard, path string, expected uint64) bool {
	if g == nil || g.root < 0 || expected == 0 || (path != "1/ns/mnt" && path != "1/ns/net") {
		return false
	}
	fd, e := unix.Openat(g.root, path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	defer unix.Close(fd)
	var a, b unix.Stat_t
	return procFS(fd, unix.NSFS_MAGIC) && unix.Fstat(fd, &a) == nil && a.Ino == expected &&
		unix.Fstatat(g.root, path, &b, 0) == nil && sameObject(a, b)
}

type limitedSystemdOutput struct{ b []byte }

func (w *limitedSystemdOutput) Write(p []byte) (int, error) {
	if len(p) > 128-len(w.b) {
		return 0, errRefused
	}
	w.b = append(w.b, p...)
	return len(p), nil
}
func socketInvocationMatches(ctx context.Context, want string) bool {
	if ctx == nil || ctx.Err() != nil || !nonzeroHex(want, 16) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Fixed trusted system-manager read-only query, no caller args, shell,
	// operation/service mutation, inherited credential/DBUS environment or
	// arbitrary command. Parent service sandbox does not grant wider privileges.
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-pager", "show", "--property=InvocationID", "--value", "drivecloud-update.socket")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "SYSTEMD_PAGER=cat", "SYSTEMD_COLORS=0"}
	out := &limitedSystemdOutput{}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	return cmd.Run() == nil && string(out.b) == want+"\n" && ctx.Err() == nil
}
func currentManagerMatches(ctx context.Context, c *privateCandidate, f journalFrame) bool {
	v := f.Generation
	return c != nil && c.proc != nil && c.proc.stable() && managerStartMatches(v.ManagerStart) &&
		journalNamespaceMatches(c.proc, "1/ns/mnt", v.MountNS) && journalNamespaceMatches(c.proc, "1/ns/net", v.NetworkNS) &&
		socketInvocationMatches(ctx, v.SocketInvocation) && c.proc.stable()
}

// OpenHostAuthority is the concrete read-only recovery-only constructor.
// No caller-selected host path, hash, identity, time, callback or authority.
// It is not an application update permission. The caller must run the actual
// stock Open/factory/DB/live runtime/session state and concrete v2 C scope
// before exposing a workable first-B Apply. Missing proof always refuses.
func OpenHostAuthority(ctx context.Context) (result *HostAuthority, err error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, errRefused
	}
	c, e := inspectProtectedCandidate(ctx)
	if e != nil {
		return nil, errRefused
	}
	defer func() {
		if err != nil {
			c.close()
		}
	}()
	if c.subject != nil || finishProtectedCandidate(ctx, c) != nil {
		return nil, errRefused
	}
	return &HostAuthority{candidate: c}, nil
}
func finishProtectedCandidate(ctx context.Context, c *privateCandidate) error {
	if c == nil || c.observation == nil {
		return errRefused
	}
	o := c.observation
	f, e := readJournalFrames(o)
	if e != nil || validateInitialJournalWindow(o, c.pair, c.anchor.OpenIssuedUnix()) != nil || !matchHistoricalJournalGenesis(c, f) || !currentManagerMatches(ctx, c, f) {
		return errRefused
	}
	c.journal = f
	// This decision is derived ONLY from the authenticated signed9 note read
	// and verified from actual protected signed outer/member, never from a
	// self-hashed local witness. Candidate signing must have had the independent
	// reviewed source/witness under the protected signing controller.
	claim := c.pair.Candidate().Claim()
	d := separateProfileDecision{digest: claim.ReviewWitnessSHA, sourceReviewSHA: claim.SourceReviewSHA, reviewedSourceCommit: c.pair.Candidate().Identity().Commit}
	witness, e := readSeparateProfileReview(o, d)
	if e != nil {
		return errRefused
	}
	profile, e := readHeld(o, stockForwardProfilePath)
	if e != nil {
		return errRefused
	}
	genesis, e := readHeld(o, stockForwardRuntimePath)
	if e != nil {
		return errRefused
	}
	priv, e := o.small(reviewedPrivilegesPath)
	if e != nil {
		return errRefused
	}
	abi, e := o.small(reviewedABIPath)
	if e != nil {
		return errRefused
	}
	if checkProfileContinuity(c.anchor, o, c.pair, profile, genesis, witness, priv, abi) != nil ||
		!o.stable() || !currentManagerMatches(ctx, c, f) || !c.liveGenerationStable(ctx) || ctx.Err() != nil {
		return errRefused
	}
	return nil
}
