package auth

import (
	"embed"
	"io/fs"
)

const AssetsURLPrefix = "/auth/assets"

//go:embed assets
var embeddedAssets embed.FS

func AssetsFS() (fs.FS, error) {
	return fs.Sub(embeddedAssets, "assets")
}
