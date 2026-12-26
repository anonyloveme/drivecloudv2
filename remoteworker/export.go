package remoteworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}

// CopyVerifiedArtifact copies one manifest entry from an independently stopped,
// supervisor-owned export directory to app-private temporary storage. The caller
// must verify ownership, job terminal state and destination before this method.
func (c *Client) CopyVerifiedArtifact(ctx context.Context, id string, a Artifact, temp string) (string, error) {
	if c == nil || !ValidID(id) || !safePath(a.Path) || a.Bytes < 0 || a.Bytes > MaxBytes || !digestPattern.MatchString(a.SHA256) || !absoluteNoSymlink(c.exportRoot) {
		return "", ErrDenied
	}
	if c.strict {
		st, e := os.Lstat(c.exportRoot)
		if e != nil || !trustedExportRoot(c.exportRoot, st) {
			return "", ErrUnavailable
		}
	}
	dir, e := filepath.Abs(temp)
	if e != nil || !absoluteNoSymlink(dir) {
		return "", ErrDenied
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() {
		return "", ErrDenied
	}
	root, e := os.OpenRoot(c.exportRoot)
	if e != nil {
		return "", ErrUnavailable
	}
	defer root.Close()
	rel := filepath.Join(id, filepath.FromSlash(a.Path))
	parts := strings.Split(id+"/"+a.Path, "/")
	for i := 1; i < len(parts); i++ {
		st, e := root.Lstat(filepath.FromSlash(strings.Join(parts[:i], "/")))
		if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", ErrInvalid
		}
	}
	st, e := root.Lstat(rel)
	if e != nil || !uniqueRegular(st) || st.Size() != a.Bytes {
		return "", ErrInvalid
	}
	f, e := openExport(root, rel)
	if e != nil {
		return "", ErrInvalid
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) || !uniqueRegular(opened) || opened.Size() != a.Bytes {
		return "", ErrInvalid
	}
	stage, e := os.MkdirTemp(dir, "worker-staging-*")
	if e != nil {
		return "", ErrUnavailable
	}
	keepStage := false
	defer func() {
		if !keepStage {
			os.Remove(stage)
		}
	}()
	out, e := os.CreateTemp(stage, "worker-verified-*")
	if e != nil {
		return "", ErrUnavailable
	}
	file := out.Name()
	keep := false
	defer func() {
		out.Close()
		if !keep {
			os.Remove(file)
		}
	}()
	hash := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, hash), io.LimitReader(contextReader{ctx, f}, a.Bytes+1))
	after, ae := f.Stat()
	current, ce := root.Lstat(rel)
	if e != nil || ae != nil || ce != nil || ctx.Err() != nil || n != a.Bytes || !uniqueRegular(after) || !uniqueRegular(current) || !os.SameFile(st, after) || !os.SameFile(st, current) || after.Size() != a.Bytes || current.Size() != a.Bytes || !after.ModTime().Equal(st.ModTime()) || !current.ModTime().Equal(st.ModTime()) || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 {
		return "", ErrInvalid
	}
	if e = out.Sync(); e != nil {
		return "", ErrUnavailable
	}
	if e = out.Close(); e != nil {
		return "", ErrUnavailable
	}
	keep = true
	keepStage = true
	return file, nil
}
