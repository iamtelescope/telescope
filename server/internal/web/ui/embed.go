package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedFiles embed.FS

func Assets() fs.FS {
	return embeddedFiles
}
