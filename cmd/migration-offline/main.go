// This binary performs ONLY offline cloned database rehearsal; no live cutover.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"telecloud/migration"
	"time"
)

func main() {
	fs := flag.NewFlagSet("drivecloud-migration-offline", flag.ContinueOnError)
	db := fs.String("snapshot", "", "consistent offline SQLite snapshot (not live database)")
	key := fs.String("key-file", "", "matching private master.key COPY")
	offline := fs.Bool("confirm-offline-copy", false, "assert source is a closed private backup, never live data")
	stage := fs.String("rehearse-into", "", "new private directory for verified staged clone; absent = read-only preflight")
	if fs.Parse(os.Args[1:]) != nil {
		os.Exit(2)
	}
	if !*offline || *db == "" || *key == "" {
		fmt.Fprintln(os.Stderr, "required: --confirm-offline-copy --snapshot PRIVATE_COPY --key-file PRIVATE_COPY [--rehearse-into NEW_STAGE]")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if *stage == "" {
		r, e := migration.InspectPath(ctx, *db, *key)
		if e != nil {
			_ = enc.Encode(map[string]string{"status": "blocked", "code": migration.FixedError(e)})
			os.Exit(2)
		}
		_ = enc.Encode(r)
		if r.Status == "blocked" {
			os.Exit(2)
		}
		return
	}
	// Source must not be under output and output must not exist; no overwrite.
	if filepath.Clean(*stage) == filepath.Dir(filepath.Clean(*db)) || filepath.Clean(*stage) == filepath.Dir(filepath.Clean(*key)) {
		fmt.Fprintln(os.Stderr, "stage_must_be_distinct")
		os.Exit(2)
	}
	r, e := migration.Rehearse(ctx, *db, *key, *stage)
	if e != nil {
		_ = enc.Encode(struct {
			Status, Code string
			Audit        migration.Audit
		}{"blocked", migration.FixedError(e), r.Audit})
		os.Exit(2)
	}
	_ = enc.Encode(r)
}
