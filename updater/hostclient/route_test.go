package hostclient

import (
	"context"
	"strings"
	"telecloud/updater/gateway"
	"testing"
	"time"
)

func TestRouteBindsBootEpochAndJob(t *testing.T) {
	ctx := context.Background()
	j := strings.Repeat("a", 32)
	old := strings.Repeat("b", 64)
	next := strings.Repeat("c", 64)
	boot := strings.Repeat("f", 32)
	v := gateway.ControlResponse{Protocol: 1, OK: true, Boot: boot, Status: gateway.Status{Open: true, Epoch: 1, ReleaseSHA: old}}
	holder := ""
	n := 0
	wire := func(_ context.Context, q gateway.ControlRequest) (gateway.ControlResponse, error) {
		switch q.Command {
		case "status":
			return v, nil
		case "fence":
			if q.Epoch != v.Status.Epoch || q.Boot != v.Boot {
				return gateway.ControlResponse{}, errRoute
			}
			holder = q.Transaction
			v.Status.Open = false
			v.Status.Epoch++
			n++
		case "drain":
			if q.Transaction != holder || q.Boot != v.Boot || q.Epoch != v.Status.Epoch || v.Status.Open {
				return gateway.ControlResponse{}, errRoute
			}
		case "open":
			if q.Transaction != holder || q.Epoch != v.Status.Epoch {
				return gateway.ControlResponse{}, errRoute
			}
			v.Status.Open = true
			v.Status.ReleaseSHA = q.ReleaseSHA
			v.Status.Epoch++
		default:
			return gateway.ControlResponse{}, errRoute
		}
		return v, nil
	}
	r := Router{wire, func() time.Time { return time.Unix(700, 0) }}
	p, e := r.Prepare(ctx, j, old)
	if e != nil {
		t.Fatal(e)
	}
	if r.FenceAndDrain(ctx, p) != nil || r.FenceAndDrain(ctx, p) != nil || n != 1 {
		t.Fatal("duplicate fence")
	}
	q := p
	q.Job = strings.Repeat("0", 32)
	if r.ProveClosed(ctx, q) == nil {
		t.Fatal("wrong transaction")
	}
	q = p
	q.Boot = strings.Repeat("1", 32)
	if r.ProveClosed(ctx, q) == nil {
		t.Fatal("wrong boot")
	}
	proof := func(context.Context) (PrivateAdmission, error) {
		return PrivateAdmission{next, "127.0.0.1:18000", old, old}, nil
	}
	saves := 0
	if r.Open(ctx, p, next, proof, func(g gateway.AdmissionGrant) error {
		if g.Boot != boot || g.Epoch != 2 || g.Expires-g.Issued != 30 {
			return errRoute
		}
		saves++
		return nil
	}) != nil || saves != 1 {
		t.Fatal("open")
	}
	if r.ProveOpen(ctx, p, next) != nil || r.ProveOpen(ctx, p, old) == nil {
		t.Fatal("identity")
	}
}
func TestRouteRejectsBadAdmission(t *testing.T) {
	sha := strings.Repeat("d", 64)
	for _, up := range []string{"localhost:18000", "127.0.0.1:018002", "127.0.0.1:22", "127.0.0.1:1234/x", "0.0.0.0:18000"} {
		if validAdmission(PrivateAdmission{sha, up, sha, sha}) {
			t.Fatal(up)
		}
	}
}
