package backupv2

import "context"

type proofKey struct{}

// WithDeploymentProof attaches the digest of the exact host-verified acceptance and artifact
// pair. It is never populated from HTTP parameters. Enabling or running daily without
// matching manual+restore evidence is not permitted, including old controls pre-migration.
func WithDeploymentProof(ctx context.Context, proof string) context.Context {
	return context.WithValue(ctx, proofKey{}, proof)
}
func deploymentProof(ctx context.Context) string {
	x, _ := ctx.Value(proofKey{}).(string)
	if !validHex(x, 32) {
		return ""
	}
	return x
}
func leaseOK(fn func() bool) bool { return fn == nil || fn() }

const qualifiedDailySQL = "SELECT EXISTS(SELECT 1 FROM backup_qualification q JOIN backup_jobs j ON j.id=q.job_id WHERE q.proof=? AND j.account_id=? AND j.peer_kind=? AND j.peer_id=? AND j.phase='committed' AND q.restored=1 AND j.validated_at>0)"

func (c *Control) SetAutomatic(ctx context.Context, enable bool) error {
	return c.SetScopedAutomatic(ctx, Scope{}, enable)
}
func (c *Control) SetScopedAutomatic(ctx context.Context, scope Scope, enable bool) error {
	if enable {
		key, e := c.recovery(ctx, true)
		if e != nil {
			return e
		}
		clear(key)
		if !scope.valid() || scope.OwnerID != c.ownerID {
			return ErrScope
		}
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return ErrJournal
	}
	defer tx.Rollback()
	if enable {
		proof := deploymentProof(ctx)
		if proof == "" {
			return ErrBusy
		}
		var found int
		if e = tx.QueryRowContext(ctx, qualifiedDailySQL, proof, scope.AccountID, scope.PeerKind, scope.PeerID).Scan(&found); e != nil {
			return ErrJournal
		}
		if found != 1 {
			return ErrBusy
		}
		if _, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO backup_daily_target(id,account_id,peer_kind,peer_id,proof) VALUES(1,?,?,?,?)", scope.AccountID, scope.PeerKind, scope.PeerID, proof); e != nil {
			return ErrJournal
		}
	} else {
		if _, e = tx.ExecContext(ctx, "DELETE FROM backup_daily_target WHERE id=1"); e != nil {
			return ErrJournal
		}
	}
	res, e := tx.ExecContext(ctx, "UPDATE control_meta SET automatic=? WHERE id=1", enable)
	if e != nil {
		return ErrJournal
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ErrJournal
	}
	if e = tx.Commit(); e != nil {
		return ErrJournal
	}
	return nil
}

func (c *Control) DailyStatus(ctx context.Context, scope Scope) (bool, bool, error) {
	p := deploymentProof(ctx)
	if !scope.valid() || scope.OwnerID != c.ownerID || p == "" {
		return false, false, nil
	}
	var q, t int
	if e := c.db.QueryRowContext(ctx, qualifiedDailySQL, p, scope.AccountID, scope.PeerKind, scope.PeerID).Scan(&q); e != nil {
		return false, false, ErrJournal
	}
	if q != 1 {
		return false, false, nil
	}
	if e := c.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM backup_daily_target WHERE id=1 AND account_id=? AND peer_kind=? AND peer_id=? AND proof=?)", scope.AccountID, scope.PeerKind, scope.PeerID, p).Scan(&t); e != nil {
		return false, false, ErrJournal
	}
	return true, t == 1, nil
}
