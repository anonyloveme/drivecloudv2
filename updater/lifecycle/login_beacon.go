package lifecycle

// The only allowed public HTML variation is one independently operator-pinned
// Cloudflare Web Analytics beacon appended before the closing body. The full
// signed local login HTML SHA remains the authority. The public response cannot
// nominate its own pin, and no other script/DOM/whitespace is normalized.
import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

const maxLogin = 2 << 20

var cfTagShape = regexp.MustCompile(`^<script type="module" src="https://static\.cloudflareinsights\.com/beacon\.min\.js/v[a-f0-9]{32,64}" integrity="sha512-([A-Za-z0-9+/]{86}==)" data-cf-beacon='([^'<>\x00-\x1f&]{1,512})' crossorigin="anonymous"></script>$`)
var cfVersion = regexp.MustCompile(`^[0-9]{4}\.[0-9]{1,2}\.[0-9]{1,3}$`)
var cfToken = regexp.MustCompile(`^[a-f0-9]{32}$`)
var closingBody = regexp.MustCompile(`^[ \t\r\n]*</body>[ \t\r\n]*</html>[ \t\r\n]*$`)

type cfData struct {
	Version string `json:"version"`
	Token   string `json:"token"`
	R       int    `json:"r"`
	SPA     int    `json:"spa"`
}

func loginSHA(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func cfBeaconTag(b []byte) bool {
	if len(b) > 1024 {
		return false
	}
	m := cfTagShape.FindSubmatch(b)
	if len(m) != 3 {
		return false
	}
	v, e := base64.StdEncoding.Strict().DecodeString(string(m[1]))
	if e != nil || len(v) != 64 || base64.StdEncoding.EncodeToString(v) != string(m[1]) {
		return false
	}
	var d cfData
	if json.Unmarshal(m[2], &d) != nil || !cfVersion.MatchString(d.Version) || !cfToken.MatchString(d.Token) || d.R != 1 || d.SPA != 2 {
		return false
	}
	raw, e := json.Marshal(d)
	return e == nil && bytes.Equal(raw, m[2])
}
func adjacentWS(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }
func loginMatches(b []byte, want, approvedBeacon, server string, local bool) bool {
	if len(b) < 2 || len(b) > maxLogin || !hexN(want, 64) {
		return false
	}
	if loginSHA(b) == want {
		return true
	}
	// Local artifact proof never normalizes. Only a separately protected pin
	// can authorize the precisely known public Cloudflare insertion.
	if local || !hexN(approvedBeacon, 64) || !strings.EqualFold(strings.TrimSpace(server), "cloudflare") {
		return false
	}
	marker := []byte("<script ")
	close := []byte("</script>")
	start := len(b) - 2048
	if start < 0 {
		start = 0
	}
	hits, lo, hi := 0, 0, 0
	for off := start; off < len(b); {
		i := bytes.Index(b[off:], marker)
		if i < 0 {
			break
		}
		i += off
		j := bytes.Index(b[i:], close)
		off = i + len(marker)
		if j < 0 {
			continue
		}
		j += i + len(close)
		raw := b[i:j]
		if len(raw) > 1024 || loginSHA(raw) != approvedBeacon {
			continue
		}
		if !cfBeaconTag(raw) || !closingBody.Match(b[j:]) {
			return false
		}
		hits++
		lo, hi = i, j
	}
	if hits != 1 {
		return false
	}
	// The only whitespace we may remove is up to eight adjacent ASCII bytes on
	// either side of the exact approved tag. Every accepted reconstruction must
	// hash to the FULL signed local index (not just a DOM or resource subset).
	left, right := 0, 0
	for left < 8 && lo-left > 0 && adjacentWS(b[lo-left-1]) {
		left++
	}
	for right < 8 && hi+right < len(b) && adjacentWS(b[hi+right]) {
		right++
	}
	for i := 0; i <= left; i++ {
		for j := 0; j <= right; j++ {
			d := sha256.New()
			d.Write(b[:lo-i])
			d.Write(b[hi+j:])
			if hex.EncodeToString(d.Sum(nil)) == want {
				return true
			}
		}
	}
	return false
}
