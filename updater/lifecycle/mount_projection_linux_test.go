//go:build linux

package lifecycle

import (
	"encoding/json"
	"strings"
	up "telecloud/updater"
	"testing"
)

func TestProjectionRequestStrict(t *testing.T) {
	h := strings.Repeat("a", 64)
	b := projectionBinding{StateSHA: h, ProfileSHA: h, ExtensionSHA: h, ActorSHA: h, CredentialSHA: h, BootID: "00000000-0000-0000-0000-000000000000", SupervisorSHA: h, Revision: 1, SupervisorDev: 1, SupervisorIno: 1}
	r := projectionRequest{1, b, h, h, 100, 120}
	if !validProjectionRequest(r, 100) {
		t.Fatal("settled")
	}
	if validProjectionRequest(r, 120) || validProjectionRequest(r, 99) {
		t.Fatal("expiry")
	}
	r.Binding.Job = strings.Repeat("b", 32)
	r.Binding.Phase = "preparing"
	if !validProjectionRequest(r, 101) {
		t.Fatal("active")
	}
	r.Binding.Phase = "run-any-command"
	if validProjectionRequest(r, 101) {
		t.Fatal("phase")
	}
	r.Binding.Phase = "preparing"
	raw, _ := json.Marshal(r)
	raw = append(raw[:len(raw)-1], []byte(`,"Path":"/home"}`)...)
	var got projectionRequest
	if up.CanonicalDecode(raw, &got) == nil {
		t.Fatal("arbitrary field")
	}
	r.Nonce = ""
	if validProjectionRequest(r, 101) {
		t.Fatal("nonce")
	}
}
