package tgclient

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"telecloud/database"
)

type guardedUploadKey struct{}
type uploadGuard func(*database.WrappedTx) error

var errUploadAuthorizationChanged = errors.New("upload authorization changed")

// ErrDriveImportNameConflict means a planned exact name was claimed between
// planning and the transactional reservation. Never overwrite or steal another
// worker's assigned name.
var ErrDriveImportNameConflict = errors.New("drive import destination name changed")

// A fresh short-lived transaction is necessary at each outbound boundary.
// Rollback is deliberate: a guard authorizes, never reserves/commits metadata.
func verifyUploadGuard(ctx context.Context, guard uploadGuard) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if guard == nil {
		return nil
	}
	tx, e := database.DB.Beginx()
	if e != nil {
		return errUploadAuthorizationChanged
	}
	defer tx.Rollback()
	if e = guard(tx); e != nil {
		return errUploadAuthorizationChanged
	}
	return ctx.Err()
}
func withUploadGuard(ctx context.Context, guard uploadGuard) context.Context {
	if guard == nil {
		return ctx
	}
	return context.WithValue(ctx, guardedUploadKey{}, guard)
}
func checkUploadGuard(ctx context.Context) error {
	guard, _ := ctx.Value(guardedUploadKey{}).(uploadGuard)
	return verifyUploadGuard(ctx, guard)
}
func reserveGuardedUpload(ctx context.Context, guard uploadGuard, filename, path, mimeType, owner string, size int64, strictName bool) (int64, string, error) {
	unlock := database.AcquireFileInsertLock(owner, path)
	defer unlock()
	if e := ctx.Err(); e != nil {
		return 0, "", e
	}
	tx, e := database.DB.Beginx()
	if e != nil {
		return 0, "", e
	}
	defer tx.Rollback()
	if e = guard(tx); e != nil {
		return 0, "", errUploadAuthorizationChanged
	}
	name := filename
	if strictName {
		var id int
		e := tx.Get(&id, "SELECT id FROM files WHERE path=? AND filename=? AND owner=? AND deleted_at IS NULL LIMIT 1", path, name, owner)
		if e == nil {
			return 0, "", ErrDriveImportNameConflict
		}
		if e != sql.ErrNoRows {
			return 0, "", e
		}
	} else {
		name = database.GetUniqueFilename(tx, path, filename, false, 0, owner)
	}
	id, e := database.InsertAndGetID(tx, "INSERT INTO files (filename,path,size,mime_type,is_folder,owner) VALUES (?,?,?,?,0,?)", name, path, size, mimeType, owner)
	if e != nil {
		return 0, "", e
	}
	if e = ctx.Err(); e != nil {
		return 0, "", e
	}
	if e = tx.Commit(); e != nil {
		return 0, "", e
	}
	return id, name, nil
}

// Upload from a bound regular descriptor, not a subsequently resolved path.
func openUploadDescriptor(path string, guarded bool) (*os.File, os.FileInfo, error) {
	if !guarded {
		f, e := os.Open(path)
		if e != nil {
			return nil, nil, e
		}
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() {
			f.Close()
			return nil, nil, errors.New("invalid upload source")
		}
		return f, st, nil
	}
	before, e := os.Lstat(path)
	if e != nil || !guardedSourceRegular(before) {
		return nil, nil, errors.New("invalid guarded upload source")
	}
	f, e := openGuardedSource(path)
	if e != nil {
		return nil, nil, e
	}
	st, e := f.Stat()
	current, ce := os.Lstat(path)
	if e != nil || ce != nil || !guardedSourceRegular(st) || !guardedSourceRegular(current) || !os.SameFile(before, st) || !os.SameFile(st, current) || before.Size() != st.Size() || current.Size() != st.Size() || !before.ModTime().Equal(st.ModTime()) || !current.ModTime().Equal(st.ModTime()) {
		f.Close()
		return nil, nil, errors.New("guarded upload source changed")
	}
	return f, st, nil
}
