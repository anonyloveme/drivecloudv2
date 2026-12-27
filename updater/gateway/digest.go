package gateway

import (
	"crypto/sha256"
	"encoding/hex"
)

func shaBytes(p []byte) string { x := sha256.Sum256(p); return hex.EncodeToString(x[:]) }
