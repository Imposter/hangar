// SPDX-License-Identifier: MIT

// Package ui holds the built web UI, embedded into the hangar binary. `npm run build` in
// this folder writes dist/; without it, dist-placeholder/ is served instead, so a plain
// `go build` works on a fresh clone.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist*
var files embed.FS

// FS returns the built UI (dist/), or the placeholder page when the UI isn't built.
func FS() fs.FS {
	for _, dir := range []string{"dist", "dist-placeholder"} {
		if _, err := fs.Stat(files, dir+"/index.html"); err == nil {
			sub, err := fs.Sub(files, dir)
			if err != nil {
				panic(err)
			}
			return sub
		}
	}
	panic("ui: no index.html embedded")
}

// Built reports whether the real UI (not the placeholder) is embedded.
func Built() bool {
	_, err := fs.Stat(files, "dist/index.html")
	return err == nil
}
