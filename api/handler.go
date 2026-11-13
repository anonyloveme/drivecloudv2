package api

import (
	"io/fs"
	"telecloud/config"
)

type Handler struct {
	cfg        *config.Config
	distFS     fs.FS
	startTG    func(cfg *config.Config)
	restartApp func()
}

func NewHandler(cfg *config.Config, distFS fs.FS, startTG func(cfg *config.Config), restartApp func()) *Handler {
	return &Handler{
		cfg:        cfg,
		distFS:     distFS,
		startTG:    startTG,
		restartApp: restartApp,
	}
}
