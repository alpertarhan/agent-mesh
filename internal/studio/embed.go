// Package studio serves Mesh Studio, the local read-only live board of sessions and message traffic:
// a loopback HTTP server behind a per-launch secret, reading the broker over its socket.
package studio

import (
	"embed"
	"io/fs"
)

//go:embed dist
var distFiles embed.FS

var distRoot, _ = fs.Sub(distFiles, "dist")
