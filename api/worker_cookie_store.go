package api

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/google/uuid"
)

var cookieScopePattern = regexp.MustCompile("^[a-f0-9]{64}$")

const isolatedCookieDirectory = "isolated-v1"

// Legacy username-named cookie files remain untouched and are never looked up.
// A cookie from a revoked/recreated account cannot be read by its replacement.
func openWorkerCookieStore(dir string, owner workerOwner, create bool) (*os.Root, string, error) {
	if dir == "" || !cookieScopePattern.MatchString(owner.scope) {
		return nil, "", errWorkerAuth
	}
	abs, e := filepath.Abs(dir)
	if e != nil {
		return nil, "", e
	}
	if create {
		if e = os.MkdirAll(abs, 0700); e != nil {
			return nil, "", e
		}
	}
	if resolved, e := filepath.EvalSymlinks(abs); e != nil || resolved != abs {
		if e != nil {
			return nil, "", e
		}
		return nil, "", errWorkerAuth
	}
	parentInfo, e := os.Lstat(abs)
	if e != nil {
		return nil, "", e
	}
	if !cookieDirectorySafe(parentInfo, false) {
		return nil, "", errWorkerAuth
	}
	parent, e := os.OpenRoot(abs)
	if e != nil {
		return nil, "", e
	}
	defer parent.Close()
	opened, e := parent.Stat(".")
	if e != nil || !os.SameFile(opened, parentInfo) {
		return nil, "", errWorkerAuth
	}
	if create {
		if e = parent.Mkdir(isolatedCookieDirectory, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, "", e
		}
	}
	st, e := parent.Lstat(isolatedCookieDirectory)
	if e != nil {
		return nil, "", e
	}
	if !cookieDirectorySafe(st, true) {
		return nil, "", errWorkerAuth
	}
	root, e := parent.OpenRoot(isolatedCookieDirectory)
	if e != nil {
		return nil, "", e
	}
	check, e := root.Stat(".")
	if e != nil || !os.SameFile(st, check) || !cookieDirectorySafe(check, true) {
		root.Close()
		return nil, "", errWorkerAuth
	}
	return root, owner.scope + ".txt", nil
}
func workerCookieMetadata(root *os.Root, name string) (os.FileInfo, error) {
	st, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !cookieFileSafe(st) || st.Size() < 1 || st.Size() > maxCookieInput {
		return nil, errWorkerAuth
	}
	return st, nil
}
func readWorkerCookie(root *os.Root, name string) ([]byte, error) {
	st, e := workerCookieMetadata(root, name)
	if e != nil {
		return nil, e
	}
	f, e := openCookieFile(root, name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !os.SameFile(st, before) || !cookieFileSafe(before) || before.Size() != st.Size() {
		return nil, errWorkerAuth
	}
	b, e := io.ReadAll(io.LimitReader(f, maxCookieInput+1))
	after, ae := f.Stat()
	current, ce := root.Lstat(name)
	if e != nil || ae != nil || ce != nil || int64(len(b)) != st.Size() || !cookieFileSafe(after) || !cookieFileSafe(current) || !os.SameFile(st, after) || !os.SameFile(st, current) || after.Size() != st.Size() || current.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) || !current.ModTime().Equal(st.ModTime()) || !cookieHeader(b) {
		zeroCookie(b)
		return nil, errWorkerAuth
	}
	return b, nil
}
func writeWorkerCookie(root *os.Root, name string, data []byte, guard func() error) error {
	if len(data) < 1 || int64(len(data)) > maxCookieInput || !cookieHeader(data) {
		return errWorkerAuth
	}
	if st, e := root.Lstat(name); e == nil && !cookieFileSafe(st) {
		return errWorkerAuth
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	tmp := "cookie-private-" + uuid.NewString()
	f, e := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer root.Remove(tmp)
	st, e := f.Stat()
	if e != nil || !cookieFileSafe(st) {
		f.Close()
		return errWorkerAuth
	}
	n, e := f.Write(data)
	if e == nil && n != len(data) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if e = guard(); e != nil {
		return e
	}
	if old, e := root.Lstat(name); e == nil && !cookieFileSafe(old) {
		return errWorkerAuth
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return root.Rename(tmp, name)
}
func zeroCookie(data []byte) {
	for i := range data {
		data[i] = 0
	}
}
