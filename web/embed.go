// Package web embeds the standalone frontend assets (saku studio & debug console)
// so cmd/saku can mount them onto the HTTP gateway without coupling frontend
// files inside internal/httpapi.
package web

import "embed"

//go:embed index.html studio.html studio
var FS embed.FS
