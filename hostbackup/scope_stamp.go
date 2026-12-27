package hostbackup

import "encoding/json"

// ScopeStamp contains no plaintext keys or IDs used for recovery. It is
// generated and compared privately; never expose it on user/admin HTTP.
type ScopeStamp struct {
	Account, Peer                    int64
	Kind, OwnerKeySHA, PreferenceSHA string
}

func (s ScopeStamp) Valid() bool {
	return s.Account > 0 && s.Peer > 0 && (s.Kind == "channel" || s.Kind == "chat") && hexID(s.OwnerKeySHA, 32) && hexID(s.PreferenceSHA, 32)
}

func (s ScopeStamp) Digest() string {
	if !s.Valid() {
		return ""
	}
	b, _ := json.Marshal(s)
	return digest(b)
}
