//go:build linux

package hostclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCandidateEffectiveNetwork(t *testing.T) {
	empty := `{"Networks":{"none":{"NetworkID":"` + strings.Repeat("1", 64) + `"}},"Ports":{}}`
	pk := testCandidate(false)
	p := CandidatePin{Plan: pk}
	for _, x := range []struct {
		s  string
		ok bool
	}{{empty, true}, {strings.Replace(empty, "none", "bridge", 1), false}, {strings.Replace(empty, `"Networks":{`, `"Networks":{"other":{},`, 1), false}, {strings.Replace(empty, `"NetworkID":`, `"IPAddress":"192.0.2.1","NetworkID":`, 1), false}, {strings.Replace(empty, strings.Repeat("1", 64), strings.Repeat("2", 64), 1), false}, {strings.Replace(empty, `"Ports":{}`, `"Ports":{"8091/tcp":[{"HostIp":"127.0.0.1","HostPort":"18091"}]}`, 1), false}} {
		var s observedNetworks
		if json.Unmarshal([]byte(x.s), &s) != nil || p.effectiveNetwork(s, true) != x.ok {
			t.Fatal("effective offline attachments mismatch")
		}
	}
	pri := testCandidate(true)
	pin := CandidatePin{Plan: pri}
	priv := `{"Networks":{"drivecloud-v2-app":{"NetworkID":"` + pri.NetworkID + `","IPAddress":"172.17.1.2","EndpointID":"` + strings.Repeat("a", 64) + `"}},"Ports":{"8091/tcp":[{"HostIp":"127.0.0.1","HostPort":"18091"}]}}`
	for _, s := range []string{priv, strings.Replace(priv, "127.0.0.1", "0.0.0.0", 1)} {
		var n observedNetworks
		if json.Unmarshal([]byte(s), &n) != nil || pin.effectiveNetwork(n, true) != (s == priv) {
			t.Fatal("private port mismatch")
		}
	}
}
