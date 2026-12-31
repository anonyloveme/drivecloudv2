//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	ht "telecloud/updater/hosttransition"
	"telecloud/updater/lifecycle"
	"telecloud/updater/startup"
)

// One-time direct host7→host10 recovery binary. Existing immutable stock
// binaries retain their legacy bootstrap entrypoints. This executable never
// falls back to legacy/bootstrap/enrollment when actual protected recovery
// proof is missing, malformed or conflicting.
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	point, e := ht.ClassifyDirectInvocation(os.Args[1:])
	if e != nil {
		refuseInvocation()
		return
	}
	switch point {
	case ht.GateDaemon:
		e = runDirect(ctx)
	case ht.GateProofHelper:
		// Actual typed helper independently authenticates its own host, PID/
		// parent/runtime/job/scope before opening stock store or any operation.
		e = lifecycle.ProveDirectTransactionMounts(ctx, os.Stdin, os.Stdout)
	case ht.GateMountHelper:
		e = lifecycle.MountDirectTransactionBackup(ctx, os.Stdin, os.Stdout)
	default:
		refuseInvocation()
		return
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "DriveCloud supervisor refused direct recovery proof or request")
		os.Exit(2)
	}
}
func refuseInvocation() {
	fmt.Fprintln(os.Stderr, "DriveCloud direct recovery supervisor refused invocation")
	os.Exit(2)
}
func runDirect(ctx context.Context) error {
	h, e := ht.OpenHostAuthority(ctx)
	if e != nil {
		return e
	}
	defer h.Close()
	if e = h.RequireHost(ctx, ht.GateDaemon); e != nil {
		return e
	}
	return startup.RunDirectRecovery(ctx, h, lifecycle.NewDirectRecovery)
}
