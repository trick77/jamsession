// Package web embeds the built UI: ui/ builds straight into dist/, which git holds only as .gitkeep (ship check and
// the image build fill it).
package web

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/trick77/ship/kit/spa"
)

//go:embed all:dist
var embedded embed.FS

// Handler serves the embedded UI at the root: files as they are, /assets/ cached forever, the shell on every other
// path outside /api, kit's 503 placeholder when the UI was not built.
func Handler() (http.Handler, error) {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil, err
	}
	return serve(dist), nil
}

func serve(dist fs.FS) http.Handler {
	return spa.Handler(dist, spa.Options{})
}
