package updater

import (
	"context"
	"io"
)

// FetchVerifiedReleaseAsset accepts only a Verified object previously made by
// signature verification for the pinned policy and fixed official source. The
// caller must check total length+digest on its private output before renaming.
func FetchVerifiedReleaseAsset(ctx context.Context, p Policy, v Verified, w io.Writer) error {
	return fetchSignedAsset(ctx, p, v, w)
}
