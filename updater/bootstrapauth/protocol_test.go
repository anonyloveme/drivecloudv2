package bootstrapauth

import (
	"strings"
	"testing"
	"time"
)

func testPin(ch string) string { return strings.Repeat(ch, 64) }
func testPlan(now time.Time) Plan {
	return Plan{BootID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", PlanSHA: testPin("a"), RuntimeSHA: testPin("b"), ReleaseSHA: testPin("c"), CID: testPin("d"), Version: Version, ExpiresUnix: now.Add(180 * time.Second).Unix()}
}
func TestCanonicalSecretFreeProtocol(t *testing.T) {
	q := request{"confirm", testPin("a"), testPin("b"), testPin("c")}
	var got request
	if decode(encode(q), &got) != nil || got != q || !got.valid() {
		t.Fatal("valid assertion rejected")
	}
	for _, s := range []string{
		`{"Operation":"begin","Session":"token"}`, `{"Operation":"begin","Password":"pw"}`, `{"Operation":"begin","Verifier":"hash"}`,
		`{"Operation":"begin","Operation":"confirm"}`, `{"operation":"begin"}`, ` {"Operation":"begin"}`,
		`{"Operation":"begin","ChallengeID":""}`, `{"Operation":"begin"}{}`,
	} {
		if decode([]byte(s), &got) == nil {
			t.Fatal("noncanonical or secret-bearing input accepted")
		}
	}
	for _, q := range []request{{Operation: "apply"}, {Operation: "available", ActorSHA: testPin("a")}, {Operation: "confirm", ChallengeID: testPin("a"), ActorSHA: testPin("b"), CredentialSHA: testPin("0")}, {Operation: "confirm", ChallengeID: "expired"}} {
		if q.valid() {
			t.Fatal("unexpected assertion shape")
		}
	}
}
func TestPlanAndChallengeScope(t *testing.T) {
	now := time.Unix(1798540000, 0)
	p := testPlan(now)
	if !p.valid(now) {
		t.Fatal("valid plan rejected")
	}
	c := Challenge{ID: testPin("f"), ExpiresUnix: now.Add(ttl).Unix(), Version: Version}
	if !c.valid(now, p) {
		t.Fatal("challenge rejected")
	}
	bad := p
	bad.Version = "2.0.0"
	if bad.valid(now) {
		t.Fatal("wrong release accepted")
	}
	bad = p
	bad.ExpiresUnix = now.Unix()
	if bad.valid(now) {
		t.Fatal("expired plan accepted")
	}
	bad = p
	bad.ExpiresUnix = now.Add(301 * time.Second).Unix()
	if bad.valid(now) {
		t.Fatal("unbounded plan accepted")
	}
	if c.valid(now.Add(ttl), p) {
		t.Fatal("expired challenge accepted")
	}
	c.ExpiresUnix = now.Add(ttl + time.Second).Unix()
	if c.valid(now, p) {
		t.Fatal("unbounded challenge accepted")
	}
	c.ExpiresUnix = now.Add(ttl - time.Second).Unix()
	p.ExpiresUnix = now.Add(ttl - 2*time.Second).Unix()
	if c.valid(now, p) {
		t.Fatal("challenge exceeds plan")
	}
}
