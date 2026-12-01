//go:build embedweb

package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var embeddedDist embed.FS

// AdminHandler serves the embedded admin files relative to the distribution root.
func AdminHandler() http.Handler {
	dist, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(dist)
}
