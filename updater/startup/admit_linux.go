//go:build linux

package startup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	tx "telecloud/updater/transaction"
	"time"
)

type openIntent struct {
	Format   int
	Job      string
	Identity tx.Identity
	Issued   int64
}

// Missing receipts may only be reconciled by an operator. Neither startup nor
// polling HTTP handlers ever execute this one-time gateway change again.
func Admit(ctx context.Context, fp, manifest string, admit func(context.Context, *tx.DiskStore, tx.Identity, string) error) error {
	if ctx == nil || ctx.Err() != nil || admit == nil {
		return errStartup
	}
	if !forwardAbsent() {
		return errStartup
	}
	p, raw, e := pins()
	if e != nil {
		return e
	}
	rec, e := recordFor(p, raw, fp, manifest, time.Now())
	if e != nil {
		return e
	}
	_, s, _, e := Open()
	if e != nil {
		return e
	}
	defer s.Close()
	unlock, e := s.Lock()
	if e != nil {
		return e
	}
	defer unlock()
	st, e := s.Load()
	if e != nil || st.Revision != 1 || st.Installed != rec.Identity || st.Highest != rec.Identity || st.Job != nil {
		return errStartup
	}
	const begin = "/etc/drivecloud-updater/bootstrap-a-open-intent.json"
	const done = "/etc/drivecloud-updater/bootstrap-a-open-receipt.json"
	if !notExist(begin) || !notExist(done) {
		return errStartup
	}
	var n [16]byte
	if _, e = rand.Read(n[:]); e != nil {
		return e
	}
	i := openIntent{1, hex.EncodeToString(n[:]), rec.Identity, time.Now().Unix()}
	v, e := json.Marshal(i)
	if e != nil || writeNew(begin, v, 0400) != nil {
		return errStartup
	}
	if admit(ctx, s, rec.Identity, i.Job) != nil {
		return errStartup
	}
	return writeNew(done, v, 0400)
}
