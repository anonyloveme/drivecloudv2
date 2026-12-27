package transaction

// legal enforces the state graph independently of callers/synthetic drivers.
// New transactions need a settled previous transaction, the actual installed
// identity, a fresh id, same-schema increasing version and an anti-rollback floor.
func legal(old, next State) bool {
	if !old.valid() || !next.valid() || old.Revision == ^uint64(0) || next.Revision != old.Revision+1 || next.Job == nil {
		return false
	}
	n := next.Job
	o := old.Job
	if o == nil || n.ID != o.ID {
		return old.AllowsNew() && n.Phase == Accepted && n.Old == old.Installed && next.Installed == old.Installed &&
			n.SnapshotSHA256 == "" && !n.Irreversible && n.Next == next.Highest &&
			(n.Next == old.Highest || newer(n.Next, old.Highest))
	}
	if n.Old != o.Old || n.Next != o.Next || !sameApplyReceipt(o.ApplyReceipt, n.ApplyReceipt) || next.Highest != old.Highest || o.Irreversible && !n.Irreversible || o.SnapshotSHA256 != "" && o.SnapshotSHA256 != n.SnapshotSHA256 {
		return false
	}
	if next.Installed != old.Installed && n.Phase != Complete {
		return false
	}
	switch o.Phase {
	case Accepted:
		return n.Phase == Preparing
	case Preparing:
		return n.Phase == Blocked || n.Phase == MaintPending
	case MaintPending:
		return n.Phase == Draining || n.Phase == RollbackPending
	case Draining:
		return n.Phase == StopPending || n.Phase == RollbackPending
	case StopPending:
		return n.Phase == SnapshotPending || n.Phase == RollbackPending
	case SnapshotPending:
		return n.Phase == TrialPending || n.Phase == RollbackPending
	case TrialPending:
		return n.Phase == ActivatePending || n.Phase == RollbackPending
	case ActivatePending:
		return n.Phase == OpenPending || n.Phase == ManualForward
	case OpenPending:
		return n.Phase == Complete || n.Phase == ManualForward
	case RollbackPending:
		return n.Phase == RolledBack || n.Phase == ManualRecovery
	}
	return false
}
