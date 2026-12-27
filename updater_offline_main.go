package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"telecloud/releaseprobe"
)

func updaterOfflineProbe() error {
	login, e := fs.ReadFile(contentFS, "web-next/dist/index.html")
	if e != nil || len(login) < 2 || len(login) > 2<<20 {
		return releaseprobe.Err
	}
	pkg := sha256.Sum256(login)
	return releaseprobe.Run(commit, hex.EncodeToString(pkg[:]), func() bool {
		s, e := fs.Sub(contentFS, "web-next/dist")
		if e != nil || !stagedAssetsReady(s) {
			return false
		}
		for _, p := range []string{"web/templates/reset-admin.html", "web/static/css/style.min.css", "web/static/css/tailwind.css", "web/static/js/common.min.js", "web/static/js/script.min.js"} {
			f, e := fs.Stat(legacyContentFS, p)
			if e != nil || !f.Mode().IsRegular() || f.Size() < 2 {
				return false
			}
		}
		return true
	})
}
