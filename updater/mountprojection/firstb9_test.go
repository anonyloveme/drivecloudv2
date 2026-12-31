//go:build linux

package mountprojection

import (
	"context"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestDirectNoCapabilityCannotOpenProcessViews(t *testing.T) {
	for _, a := range []*ht.FirstB9ScopeAuthority{nil, {}} {
		if n, e := DuplicateFirstB9(context.Background(), nil, "/not-a-job", 0, 0, tx.Identity{}, a); e == nil || n != 0 {
			t.Fatal("unguarded direct mount")
		}
	}
}
