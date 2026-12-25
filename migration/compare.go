package migration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"hash"
	"math"
	"sort"
	"strings"
)

const maxRows = 1_000_000
const maxColumns = 128
const maxTables = 128
const maxCell = 64 << 20

type tableFingerprint struct {
	cols   []Column
	count  int
	digest [32]byte
}
type snapshot struct {
	tables map[string]tableFingerprint
	schema map[string]string
	total  int
}
type Comparison struct {
	Equal   bool `json:"original_metadata_equal"`
	Tables  int  `json:"original_tables"`
	Rows    int  `json:"original_rows"`
	Changed int  `json:"changed_original_tables_or_objects"`
}

func writeBytes(h hash.Hash, p []byte) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(len(p)))
	h.Write(b[:])
	h.Write(p)
}
func writeValue(h hash.Hash, v any, kind string) error {
	writeBytes(h, []byte(kind))
	switch kind {
	case "null":
		if v != nil {
			return errors.New("value_type_mismatch")
		}
	case "text", "blob":
		switch x := v.(type) {
		case []byte:
			if len(x) > maxCell {
				return errors.New("cell_limit")
			}
			writeBytes(h, x)
		case string:
			if len(x) > maxCell {
				return errors.New("cell_limit")
			}
			writeBytes(h, []byte(x))
		default:
			return errors.New("value_type_mismatch")
		}
	case "integer":
		x, ok := v.(int64)
		if !ok {
			return errors.New("value_type_mismatch")
		}
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], uint64(x))
		writeBytes(h, b[:])
	case "real":
		x, ok := v.(float64)
		if !ok {
			return errors.New("value_type_mismatch")
		}
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(x))
		writeBytes(h, b[:])
	default:
		return errors.New("unsupported_storage_type")
	}
	return nil
}
func fingerprint(ctx context.Context, q queryer, t string, cols []Column) (tableFingerprint, error) {
	return fingerprintOriginal(ctx, q, t, cols, false)
}

// Omit exactly the two explicitly verified new legacy Google binding keys.
// No generic caller-provided SQL predicate or exclusions are accepted.
func fingerprintOriginal(ctx context.Context, q queryer, t string, cols []Column, googleAdded bool) (tableFingerprint, error) {
	res := tableFingerprint{cols: cols}
	if len(cols) < 1 || len(cols) > maxColumns {
		return res, errors.New("column_count_limit")
	}
	var fields []string
	for _, c := range cols {
		n := ident(c.Name)
		fields = append(fields, "typeof("+n+")", "CASE WHEN typeof("+n+") IN ('text','blob') THEN CAST("+n+" AS BLOB) ELSE "+n+" END")
	}
	query := "SELECT " + strings.Join(fields, ",") + " FROM " + ident(t)
	var args []any
	if googleAdded {
		if t != "settings" {
			return res, errors.New("google_legacy_binding_invalid")
		}
		query += " WHERE key IS NULL OR key NOT IN (?,?)"
		args = []any{legacyGoogleOwnerKey, legacyGoogleGrantKey}
	}
	rows, e := q.QueryContext(ctx, query, args...)
	if e != nil {
		return res, errors.New("table_read_failed")
	}
	defer rows.Close()
	var hashes [][32]byte
	for rows.Next() {
		if len(hashes) >= maxRows {
			return res, errors.New("row_limit")
		}
		kinds := make([]string, len(cols))
		vals := make([]any, len(cols))
		dest := make([]any, 0, len(cols)*2)
		for i := range cols {
			dest = append(dest, &kinds[i], &vals[i])
		}
		if rows.Scan(dest...) != nil {
			return res, errors.New("row_read_failed")
		}
		h := sha256.New()
		for i := range cols {
			if e = writeValue(h, vals[i], kinds[i]); e != nil {
				return res, e
			}
		}
		var d [32]byte
		copy(d[:], h.Sum(nil))
		hashes = append(hashes, d)
	}
	if rows.Err() != nil {
		return res, errors.New("table_read_failed")
	}
	sort.Slice(hashes, func(i, j int) bool { return bytes.Compare(hashes[i][:], hashes[j][:]) < 0 })
	h := sha256.New()
	for _, c := range cols {
		writeBytes(h, []byte(c.Name))
		writeBytes(h, []byte(c.Type))
	}
	for _, d := range hashes {
		h.Write(d[:])
	}
	copy(res.digest[:], h.Sum(nil))
	res.count = len(hashes)
	return res, nil
}
func captureSchema(ctx context.Context, q queryer) ([]string, map[string]string, error) {
	rows, e := q.QueryContext(ctx, `SELECT type,name,sql FROM sqlite_master WHERE type IN ('table','index','trigger','view') ORDER BY type,name`)
	if e != nil {
		return nil, nil, errors.New("schema_metadata_unreadable")
	}
	defer rows.Close()
	names := []string{}
	obj := map[string]string{}
	for rows.Next() {
		var typ, name string
		var text sql.NullString
		if rows.Scan(&typ, &name, &text) != nil || !validIdent(name) {
			return nil, nil, errors.New("unsupported_schema_identifier")
		}
		if typ == "table" {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(text.String)), "CREATE VIRTUAL TABLE") {
				return nil, nil, errors.New("unsupported_virtual_table")
			}
			names = append(names, name)
		} else {
			obj[typ+":"+name] = text.String
		}
	}
	if rows.Err() != nil || len(names) > maxTables {
		return nil, nil, errors.New("schema_count_limit")
	}
	return names, obj, nil
}
func Capture(ctx context.Context, q queryer) (snapshot, error) {
	s := snapshot{tables: map[string]tableFingerprint{}}
	names, obj, e := captureSchema(ctx, q)
	if e != nil {
		return s, e
	}
	s.schema = obj
	for _, t := range names {
		if t == ledger {
			continue
		}
		cs, e := columns(ctx, q, t)
		if e != nil {
			return s, e
		}
		v, e := fingerprint(ctx, q, t, cs)
		if e != nil {
			return s, e
		}
		s.total += v.count
		if s.total > maxRows {
			return s, errors.New("snapshot_row_limit")
		}
		s.tables[t] = v
	}
	return s, nil
}
func Compare(ctx context.Context, q queryer, before snapshot) (Comparison, error) {
	return compareWithLegacyGoogle(ctx, q, before, nil)
}

func compareWithLegacyGoogle(ctx context.Context, q queryer, before snapshot, binding *legacyGooglePlan) (Comparison, error) {
	if binding != nil {
		if e := binding.verifyAdded(ctx, q); e != nil {
			return Comparison{}, e
		}
	}
	r := Comparison{Equal: true, Tables: len(before.tables), Rows: before.total}
	names, obj, e := captureSchema(ctx, q)
	if e != nil {
		return r, e
	}
	present := map[string]bool{}
	for _, n := range names {
		present[n] = true
	}
	for t, old := range before.tables {
		if !present[t] {
			r.Changed++
			continue
		}
		cs, e := columns(ctx, q, t)
		if e != nil {
			return r, e
		}
		mapped := map[string]Column{}
		for _, c := range cs {
			mapped[c.Name] = c
		}
		missing := false
		for _, c := range old.cols {
			if mapped[c.Name] != c {
				missing = true
				break
			}
		}
		if missing {
			r.Changed++
			continue
		}
		now, e := fingerprintOriginal(ctx, q, t, old.cols, binding != nil && t == "settings")
		if e != nil {
			return r, e
		}
		if old.count != now.count || old.digest != now.digest {
			r.Changed++
		}
	}
	for k, v := range before.schema {
		w, ok := obj[k]
		if !ok || v != w {
			r.Changed++
		}
	}
	r.Equal = r.Changed == 0
	return r, nil
}
