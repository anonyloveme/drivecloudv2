//go:build linux

package mountprojection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

// DuplicateFirstB9 applies only to the precise protected recovery capability.
// No user supplied root, file list, release number or scope callback.
func DuplicateFirstB9(ctx context.Context, raw []byte, path string, supervisor, docker int, expected tx.Identity, a *ht.FirstB9ScopeAuthority) (uint64, error) {
	if ctx == nil || a == nil || a.Target() != expected || !ht.DirectFirstB9Target(expected) || a.Require(ctx) != nil {
		return 0, hold
	}
	n, e := reconcileRetained(raw, path, supervisor, docker, func(h, d, v int, p string) (scope, error) {
		var out scope
		if ctx.Err() != nil {
			return out, hold
		}
		for i, root := range []int{h, d, v} {
			cur, e := retainedFirstB9Scope(root, p, expected, a)
			if e != nil || i > 0 && !cur.equal(out) {
				return scope{}, hold
			}
			if i == 0 {
				out = cur
			}
		}
		return out, nil
	})
	if e != nil || n == 0 || a.Require(ctx) != nil {
		return 0, hold
	}
	return n, nil
}

func retainedFirstB9Scope(root int, path string, id tx.Identity, a *ht.FirstB9ScopeAuthority) (scope, error) {
	var no scope
	if a == nil || a.Target() != id || !ht.DirectFirstB9Target(id) {
		return no, hold
	}
	base := State + "/backup-v2/pools/" + a.PoolID()
	res := State + "/backup-v2/reserved/" + id.ManifestSHA256
	var db pool
	var r provision
	seen := map[string]bool{}
	poolSeen, grantSeen := false, false
	for _, pin := range a.EvidencePins() {
		if pin.Path == "" || !hexN(pin.SHA, 64) || seen[pin.Path] {
			return no, hold
		}
		seen[pin.Path] = true
		raw, e := protectedDirectLimit(root, pin.Path, pin.Max)
		if e != nil {
			return no, hold
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != pin.SHA {
			return no, hold
		}
		switch pin.Path {
		case base + "/pool.json":
			if pin.SHA != a.PoolSHA() || json.Unmarshal(raw, &db) != nil {
				return no, hold
			}
			poolSeen = true
		case res + "/provision.json":
			if pin.SHA != a.ProvisionSHA() || json.Unmarshal(raw, &r) != nil {
				return no, hold
			}
			grantSeen = true
		}
	}
	if !poolSeen || !grantSeen || len(seen) != 9 || db.ID != a.PoolID() || len(db.Slots) != 2 || r.Target != id {
		return no, hold
	}
	return finishScope(func(p string) ([]byte, error) { return protectedDirectLimit(root, p, 65536) }, path, id, base, res, db, r)
}
