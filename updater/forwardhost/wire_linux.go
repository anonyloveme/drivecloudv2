//go:build linux

package forwardhost

import (
	"bytes"
	"encoding/json"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
)

func upCanonicalReceipt(b []byte, r ba.Receipt) error {
	x, e := json.Marshal(r)
	if e != nil || !bytes.Equal(x, b) {
		return refusal
	}
	return nil
}
func readCanonical(path string, dst any, n int64) error {
	b, e := protected(path, n)
	if e != nil || up.CanonicalDecode(b, dst) != nil {
		return refusal
	}
	return nil
}
