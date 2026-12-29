//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"telecloud/updater/forwardhost"
	"telecloud/updater/lifecycle"
	"telecloud/updater/startup"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	var e error
	switch {
	case len(os.Args) == 4 && os.Args[1] == "forward-materialize-profile":
		e = forwardhost.MaterializeProfile(ctx, os.Args[2], os.Args[3])
	case len(os.Args) == 4 && os.Args[1] == "bootstrap-forward":
		e = startup.BootstrapForward(ctx, os.Args[2], os.Args[3], forwardhost.Prove)
	case len(os.Args) == 4 && os.Args[1] == "admit-bootstrap-forward":
		e = startup.AdmitForward(ctx, os.Args[2], os.Args[3], forwardhost.Prove, lifecycle.AdmitGenesis)
	case len(os.Args) == 2 && os.Args[1] == "forward-enroll-serve":
		e = forwardhost.Serve(ctx)
	case len(os.Args) == 2 && os.Args[1] == "prove-transaction-mounts":
		e = lifecycle.ProveTransactionMounts(ctx, os.Stdin, os.Stdout)
	case len(os.Args) == 2 && os.Args[1] == "mount-transaction-backup":
		e = lifecycle.MountTransactionBackup(ctx, os.Stdin, os.Stdout)
	case len(os.Args) == 1:
		e = startup.Run(ctx, lifecycle.New)
	case len(os.Args) == 4 && os.Args[1] == "admit-bootstrap-a":
		e = startup.Admit(ctx, os.Args[2], os.Args[3], lifecycle.AdmitGenesis)
	case len(os.Args) == 4 && os.Args[1] == "bootstrap-a":
		e = startup.Bootstrap(ctx, os.Args[2], os.Args[3], lifecycle.ProveBootstrap)
	default:
		fmt.Fprintln(os.Stderr, "DriveCloud supervisor refused invocation")
		os.Exit(2)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, "DriveCloud supervisor refused startup or enrollment")
		os.Exit(2)
	}
}
