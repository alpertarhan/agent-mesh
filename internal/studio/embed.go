package studio

import (
	"embed"
	"io/fs"
)

//go:embed dist
var distFiles embed.FS

var distRoot, _ = fs.Sub(distFiles, "dist")
