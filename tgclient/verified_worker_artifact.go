package tgclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

type verifiedWorkerArtifactKey struct{}
type verifiedWorkerArtifact struct {
	bytes int64
	sha   string
}

func WithVerifiedWorkerArtifact(ctx context.Context, size int64, sha string) context.Context {
	return context.WithValue(ctx, verifiedWorkerArtifactKey{}, verifiedWorkerArtifact{size, sha})
}

type guardedArtifactReader struct {
	ctx context.Context
	r   io.Reader
}

func (r guardedArtifactReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}
func verifyWorkerDescriptor(ctx context.Context, f *os.File, fi os.FileInfo) error {
	expected, ok := ctx.Value(verifiedWorkerArtifactKey{}).(verifiedWorkerArtifact)
	if !ok {
		return nil
	}
	if expected.bytes <= 0 || expected.bytes != fi.Size() || len(expected.sha) != 64 {
		return errUploadAuthorizationChanged
	}
	hash := sha256.New()
	n, e := io.Copy(hash, guardedArtifactReader{ctx, io.NewSectionReader(f, 0, expected.bytes)})
	after, ae := f.Stat()
	if e != nil || ae != nil || n != expected.bytes || hex.EncodeToString(hash.Sum(nil)) != expected.sha || !guardedSourceRegular(after) || after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		return errUploadAuthorizationChanged
	}
	return nil
}
