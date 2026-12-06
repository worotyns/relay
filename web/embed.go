// Package web exposes the embedded production frontend build.
package web

import "embed"

// Dist contains the Vite build output. In development the Go server does not use
// it; Vite serves the app and proxies /api.
//
//go:embed all:dist
var Dist embed.FS
