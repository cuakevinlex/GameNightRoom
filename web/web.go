// Package web embeds the frontend (plain HTML/CSS/JS in ./static) into the
// Go binary at compile time, so the server needs no files on disk.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static returns the frontend files, rooted at the static folder.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // only possible if the embed directive above is wrong
	}
	return sub
}
