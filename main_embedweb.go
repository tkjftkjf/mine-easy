//go:build embedweb

package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web/dist
var webDist embed.FS

func init() {
	dist, err := fs.Sub(webDist, "web/dist")
	if err != nil {
		panic(err)
	}
	webHandler = http.FileServer(http.FS(dist))
}
