//go:build linux

package lifecycle

import (
	"strings"
	"testing"
)

func TestCompatibleSignedClaimUniqueExactOrDenied(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("c", 64)
	s := compatPrefix + a + ":" + b
	p, q, ok := profileClaim([]string{"notes", s})
	if !ok || p != a || q != b {
		t.Fatal("missing exact profile")
	}
	for _, notes := range [][]string{nil, {s, s}, {strings.ToUpper(s)}, {s, "drivecloud-profile-v2:" + a + ":" + b}, {" " + s}, {compatPrefix + a + ":x"}} {
		if _, _, ok := profileClaim(notes); ok {
			t.Fatal("ambiguous claim")
		}
	}
}
