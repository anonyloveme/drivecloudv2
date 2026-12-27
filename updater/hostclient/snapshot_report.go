package hostclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"telecloud/updater/transaction"
)

var errSnapshot = errors.New("snapshot_proof_unverified")

type snapshotResult struct {
	Archive struct {
		Tree, Key, Asset, Worker, Config string
		Entries, Bytes                   int64
	}
	Database struct {
		Schema, Rows, Sessions string
		Tables, Records        int64
	}
}

func snapshotProof(raw []byte, old transaction.Identity) (transaction.SnapshotProof, error) {
	if len(raw) < 2 || len(raw) > 4096 || !old.Valid() {
		return transaction.SnapshotProof{}, errSnapshot
	}
	var r snapshotResult
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var extra any
	if dec.Decode(&r) != nil || dec.Decode(&extra) != io.EOF || r.Archive.Entries < 2 || r.Archive.Bytes < 64 || r.Database.Tables < 1 || r.Database.Records < 0 {
		return transaction.SnapshotProof{}, errSnapshot
	}
	// Archive.Tree commits to every byte and metadata including the raw database
	// and any WAL. Schema/Rows/Sessions independently cover the normalized SQLite
	// state, including committed WAL cells.
	p := transaction.SnapshotProof{App: old.ArtifactSHA256, Database: r.Archive.Tree, Schema: r.Database.Schema, Rows: r.Database.Rows, Key: r.Archive.Key, Assets: r.Archive.Asset, Sessions: r.Database.Sessions, Worker: r.Archive.Worker, Config: r.Archive.Config}
	if !p.OK(old) {
		return transaction.SnapshotProof{}, errSnapshot
	}
	return p, nil
}

type SourceSealer func(context.Context) error

func runSnapshotProtocol(ctx context.Context, from io.Reader, to io.Writer, seal SourceSealer, old transaction.Identity) (transaction.SnapshotProof, error) {
	scan := bufio.NewScanner(from)
	scan.Buffer(make([]byte, 4160), 4160)
	n := 0
	var p transaction.SnapshotProof
	for scan.Scan() {
		if ctx.Err() != nil {
			return transaction.SnapshotProof{}, errSnapshot
		}
		line := scan.Text()
		if n < 6 {
			n++
			token := "SEAL " + strconv.Itoa(n)
			if line != token || seal == nil || seal(ctx) != nil {
				return transaction.SnapshotProof{}, errSnapshot
			}
			if _, e := io.WriteString(to, token+" OK\n"); e != nil {
				return transaction.SnapshotProof{}, errSnapshot
			}
			continue
		}
		if n != 6 || len(line) < 8 || line[:7] != "RESULT " {
			return transaction.SnapshotProof{}, errSnapshot
		}
		var e error
		p, e = snapshotProof([]byte(line[7:]), old)
		if e != nil {
			return transaction.SnapshotProof{}, e
		}
		n++
	}
	if scan.Err() != nil || n != 7 {
		return transaction.SnapshotProof{}, errSnapshot
	}
	return p, nil
}
