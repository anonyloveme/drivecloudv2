package hostclient

import (
	"context"
	"errors"
	"strings"
	"telecloud/updater/gateway"
	"testing"
	"time"
)

func TestBootstrapNoImplicitRecovery(t *testing.T) {
	ctx := context.Background()
	j := strings.Repeat("a", 32)
	h := strings.Repeat("c", 64)
	a := PrivateAdmission{h, "127.0.0.1:18190", h, h}
	proof := func(context.Context) (PrivateAdmission, error) { return a, nil }
	approve := func(context.Context, string, string) error { return nil }
	state := gateway.ControlResponse{Protocol: 1, OK: true, Boot: strings.Repeat("b", 32)}
	writes := 0
	r := Router{func(c context.Context, q gateway.ControlRequest) (gateway.ControlResponse, error) {
		switch q.Command {
		case "open":
			if state.Status.Open || q.Epoch != 0 {
				return gateway.ControlResponse{}, errRoute
			}
			state.Status.Open = true
			state.Status.Epoch = 1
			state.Status.ReleaseSHA = h
		case "status":
		default:
			return gateway.ControlResponse{}, errRoute
		}
		return state, nil
	}, func() time.Time { return time.Unix(710, 0) }}
	save := func(g gateway.AdmissionGrant) error { writes++; return nil }
	if r.BootstrapOpen(ctx, j, h, proof, func(context.Context, string, string) error { return errors.New("in flight") }, save) == nil || writes != 0 {
		t.Fatal("unexpected bootstrap")
	}
	if r.BootstrapOpen(ctx, j, h, proof, approve, save) != nil || writes != 1 {
		t.Fatal("bootstrap")
	}
	if r.BootstrapOpen(ctx, j, h, proof, approve, save) == nil || writes != 1 {
		t.Fatal("repeat bootstrap")
	}
}
