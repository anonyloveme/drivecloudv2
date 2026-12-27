//go:build linux

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"telecloud/updater/gateway"
)

func main() {
	if len(os.Args) != 1 {
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if e := gateway.RunActivated(ctx); e != nil && ctx.Err() == nil {
		os.Exit(2)
	}
}
