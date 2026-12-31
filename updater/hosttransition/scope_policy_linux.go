//go:build linux

package hosttransition

// These read-only values describe an already authenticated installation;
// they do not supply or replace a scope or verified operating condition.
func (s *FirstB9ScopeAuthority) Repository() string {
	if s == nil {
		return ""
	}
	return s.cap.Repository
}
func (s *FirstB9ScopeAuthority) Channel() string {
	if s == nil {
		return ""
	}
	return s.cap.Channel
}
func (h *HostAuthority) SupervisorFile() (uint64, uint64, string) {
	r, ok := h.record()
	if !ok {
		return 0, 0, ""
	}
	f := r.Installed[0]
	return f.Dev, f.Ino, r.Current.Members[0].SHA
}
