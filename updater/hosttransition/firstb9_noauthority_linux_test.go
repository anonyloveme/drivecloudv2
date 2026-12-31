//go:build linux

package hosttransition

import (
	"context"
	"testing"
)

func TestGenuineFirstB9ScopeRequired(t *testing.T) {
	c := context.Background()
	for _, h := range []*HostAuthority{nil, {}} {
		if sc, e := ReadFirstB9Scope(c, h); sc != nil || e == nil {
			t.Fatal("scope constructed without actual installation")
		}
	}
	for _, sc := range []*FirstB9ScopeAuthority{nil, {}} {
		if sc.Require(c) == nil || sc.CurrentFirstB(c, base2()) {
			t.Fatal("empty scope accepted")
		}
	}
}
