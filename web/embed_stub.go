//go:build !embedweb

package web

import (
	"io/fs"
	"net/http"
	"os"
)

// AdminHandler serves the admin distribution from disk, if it has been built.
func AdminHandler() http.Handler {
	dir := os.Getenv("PAVO_WEB_DIST_DIR")
	if dir == "" {
		dir = "web/dist"
	}
	dist := os.DirFS(dir)
	if info, err := fs.Stat(dist, "index.html"); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return http.FileServerFS(dist)
}
