package hostclient

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

// Reject ambiguous JSON (duplicate keys incl. case-fold aliases) at any depth.
// Bounded depth and token count prevent malformed private ledger data causing
// excessive memory/stack use; the bytes were size-limited before this check.
func workerUnambiguous(v []byte) bool {
	d := json.NewDecoder(bytes.NewReader(v))
	d.UseNumber()
	n := 0
	var one func(int) bool
	one = func(depth int) bool {
		n++
		if depth > 32 || n > 300000 {
			return false
		}
		t, e := d.Token()
		if e != nil {
			return false
		}
		k, ok := t.(json.Delim)
		if !ok {
			return true
		}
		switch k {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, e := d.Token()
				s, ok := key.(string)
				if e != nil || !ok {
					return false
				}
				s = strings.ToLower(s)
				if seen[s] {
					return false
				}
				seen[s] = true
				if !one(depth + 1) {
					return false
				}
			}
			t, e = d.Token()
			return e == nil && t == json.Delim('}')
		case '[':
			for d.More() {
				if !one(depth + 1) {
					return false
				}
			}
			t, e = d.Token()
			return e == nil && t == json.Delim(']')
		}
		return false
	}
	if !one(0) {
		return false
	}
	_, e := d.Token()
	return e == io.EOF
}
