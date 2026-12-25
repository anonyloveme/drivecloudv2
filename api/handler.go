package api

import (
	"context"
	"io/fs"
	"telecloud/config"
	"telecloud/tgclient"
)

type Handler struct {
	setupLease    setupLease
	cfg           *config.Config
	distFS        fs.FS
	startTG       func(cfg *config.Config)
	restartApp    func()
	processUpload func(context.Context, string, string, string, string, string, *config.Config, bool, string)
}

func NewHandler(cfg *config.Config, distFS fs.FS, startTG func(cfg *config.Config), restartApp func()) *Handler {
	return &Handler{
		cfg:           cfg,
		distFS:        distFS,
		startTG:       startTG,
		restartApp:    restartApp,
		processUpload: tgclient.ProcessCompleteUpload,
	}
}
