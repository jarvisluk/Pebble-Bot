package web

import (
	"embed"
	"io/fs"
	"mime"
)

func init() {
	// Ensure canonical MIME types even on Windows hosts where the registry
	// overrides .svg/.css/.js with text/plain (breaking X-Content-Type-Options: nosniff).
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
	_ = mime.AddExtensionType(".css", "text/css; charset=utf-8")
	_ = mime.AddExtensionType(".js", "text/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".mjs", "text/javascript; charset=utf-8")
}

//go:embed all:dist
var distEmbed embed.FS

func DistFS() fs.FS {
	sub, err := fs.Sub(distEmbed, "dist")
	if err != nil {
		return distEmbed
	}
	return sub
}
