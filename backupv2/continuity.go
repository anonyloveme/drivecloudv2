package backupv2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func localSHA(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// No recovery or master key decryption. Read exactly one catalog identity and
// the extant automatic target/qualification in one read-only transaction.
func ReadContinuity(ctx context.Context, parent string) (string, string, error) {
	dir := filepath.Join(parent, controlDirName)
	p := filepath.Join(dir, controlFile)
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return "", "", ErrScope
	}
	d, e := os.Lstat(dir)
	if e != nil || !d.IsDir() || d.Mode().Perm()&0077 != 0 {
		return "", "", ErrScope
	}
	z, e := os.Lstat(p)
	if e != nil || !z.Mode().IsRegular() {
		return "", "", ErrScope
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(p)}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}
	u.RawQuery = "mode=ro&_pragma=query_only(ON)&_pragma=trusted_schema(OFF)&_pragma=busy_timeout(1000)"
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return "", "", ErrScope
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return "", "", ErrScope
	}
	defer tx.Rollback()
	var owner string
	var key []byte
	var verified, automatic int
	if tx.QueryRowContext(ctx, "SELECT owner_id,wrapped_recovery,recovery_verified,automatic FROM control_meta WHERE id=1 AND COALESCE(length(wrapped_recovery),0)<=4096").Scan(&owner, &key, &verified, &automatic) != nil || !validHex(owner, 16) || verified < 0 || verified > 1 || automatic < 0 || automatic > 1 {
		return "", "", ErrScope
	}
	k := localSHA(struct {
		Owner    string
		Wrapped  []byte
		Verified int
	}{owner, key, verified})
	clear(key)
	var kind, proof string
	var account, peer int64
	var qualified int
	e = tx.QueryRowContext(ctx, "SELECT account_id,peer_kind,peer_id,proof FROM backup_daily_target WHERE id=1").Scan(&account, &kind, &peer, &proof)
	if e == sql.ErrNoRows {
		if automatic != 0 {
			return "", "", ErrScope
		}
	} else if e != nil || !validHex(proof, 32) || account <= 0 || peer <= 0 || kind != "chat" && kind != "channel" || tx.QueryRowContext(ctx, qualifiedDailySQL, proof, account, kind, peer).Scan(&qualified) != nil || automatic == 1 && qualified != 1 {
		return "", "", ErrScope
	}
	t := localSHA(struct {
		A, Q          int
		Account, Peer int64
		Kind, Proof   string
	}{automatic, qualified, account, peer, kind, proof})
	if tx.Commit() != nil {
		return "", "", ErrScope
	}
	return k, t, nil
}
