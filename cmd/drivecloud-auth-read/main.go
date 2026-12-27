// Linux-only nonprivileged read helper for the updater. Call only inside the
// root-controlled read-only evidence jail. Reauthentication returns the bcrypt
// verifier only to the trusted root parent over its existing anonymous pipe.
// No password or plaintext record is logged. No network/listener code.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"io"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"telecloud/updater/authevidence"
	"time"
)

var denied = errors.New("denied")

type leaseRequest = authevidence.Request

type binding struct {
	ActorSHA      string `json:"actor_sha256"`
	CredentialSHA string `json:"credential_sha256"`
	Expires       int64  `json:"expires_unix"`
	Verifier      []byte `json:"verifier,omitempty"`
}

var dbname = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,71}[.](sqlite|sqlite3|db)$")

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func lookup(ctx context.Context, path, session string, reauth bool) (binding, error) {
	return lookupMode(ctx, path, session, reauth, false)
}
func lookupMode(ctx context.Context, path, session string, reauth, sealed bool) (binding, error) {
	abs := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(abs, "/") {
		abs = "/" + abs
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Set("mode", "ro")
	if sealed {
		if reauth {
			return binding{}, denied
		}
		clean := true
		for _, suf := range []string{"-wal", "-journal"} {
			f, e := os.Lstat(path + suf)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil || !f.Mode().IsRegular() {
				return binding{}, denied
			}
			if f.Size() != 0 {
				clean = false
			}
		}
		if clean {
			q.Set("immutable", "1")
		}
	}
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "trusted_schema(0)")
	q.Add("_pragma", "busy_timeout(350)")
	u.RawQuery = q.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return binding{}, denied
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	conn, e := db.Conn(ctx)
	if e != nil {
		return binding{}, denied
	}
	defer conn.Close()
	var tables, readonly, trusted int
	if conn.QueryRowContext(ctx, "PRAGMA query_only").Scan(&readonly) != nil || readonly != 1 || conn.QueryRowContext(ctx, "PRAGMA trusted_schema").Scan(&trusted) != nil || trusted != 0 || conn.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_list WHERE schema='main' AND type='table' AND name IN ('sessions','settings')").Scan(&tables) != nil || tables != 2 {
		return binding{}, denied
	}
	// No arbitrary DB content is returned; require a single exact admin row.
	rows, e := conn.QueryContext(ctx, `SELECT s.username,s.expires_at,p.value FROM sessions s JOIN settings a ON a.key='admin_username' AND a.value=s.username JOIN settings p ON p.key='admin_password_hash' WHERE s.token=? AND length(s.username) BETWEEN 1 AND 255 AND length(p.value)=60 LIMIT 2`, session)
	if e != nil {
		return binding{}, denied
	}
	defer rows.Close()
	var actor, hash string
	var expiry time.Time
	if !rows.Next() || rows.Scan(&actor, &expiry, &hash) != nil || rows.Next() || rows.Err() != nil || !expiry.After(time.Now()) || len(actor) > 1024 || len(hash) != 60 {
		return binding{}, denied
	}
	n, e := bcrypt.Cost([]byte(hash))
	if e != nil || n < bcrypt.DefaultCost || n > 14 {
		return binding{}, denied
	}
	v := binding{ActorSHA: digest(actor), CredentialSHA: digest(hash), Expires: expiry.Unix()}
	if reauth {
		v.Verifier = []byte(hash)
	}
	return v, nil
}

// readPinned returns no credential binding across a changed mount generation.
// The helper performs metadata checks immediately around the SQL read; the
// root caller independently repeats the authoritative runtime resolver too.
func readPinned(ctx context.Context, r leaseRequest, check func(leaseRequest) bool, query func(context.Context, string, string, bool, bool) (binding, error)) (binding, error) {
	if ctx == nil || ctx.Err() != nil || check == nil || query == nil || !check(r) {
		return binding{}, denied
	}
	v, e := query(ctx, "/evidence/"+r.Name, r.Session, r.Reauth, r.Stopped)
	if e != nil || ctx.Err() != nil || !check(r) {
		clear(v.Verifier)
		return binding{}, denied
	}
	return v, nil
}
func run() error {
	raw, e := io.ReadAll(io.LimitReader(os.Stdin, 1025))
	if e != nil || len(raw) > 1024 {
		return denied
	}
	defer clear(raw)
	var r leaseRequest
	if json.Unmarshal(raw, &r) != nil {
		return denied
	}
	exact, _ := json.Marshal(r)
	defer clear(exact)
	if !bytes.Equal(raw, exact) || len(r.Session) < 32 || len(r.Session) > 128 || !dbname.MatchString(r.Name) {
		return denied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	v, e := readPinned(ctx, r, verifyEvidence, lookupMode)
	if e != nil {
		return denied
	}
	defer clear(v.Verifier)
	out, _ := json.Marshal(v)
	defer clear(out)
	_, e = os.Stdout.Write(out)
	return e
}
func main() {
	if len(os.Args) != 1 || run() != nil {
		os.Exit(1)
	}
}
