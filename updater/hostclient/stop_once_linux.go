//go:build linux

package hostclient

import (
	"context"
)

func stopExactOnce(c context.Context, o Observed, ready func(context.Context) bool, save func(Observed) error, send func(func() bool) error) error {
	if c == nil || c.Err() != nil || ready == nil || save == nil || send == nil || !canonHex(o.CID, 64) || !canonHex(o.ArtifactSHA, 64) || !canonHex(o.SpecSHA, 64) || len(o.Process) < 8 || !ready(c) {
		return ErrRuntime
	}
	if save(o) != nil || !ready(c) {
		return ErrRuntime
	}
	return send(func() bool { return c.Err() == nil && ready(c) })
}
