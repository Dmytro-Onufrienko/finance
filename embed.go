// Package finance exposes build artifacts embedded into the binary.
package finance

import "embed"

// Static holds generated assets (css, js, fonts, htmx). Built by `make build`.
//
//go:embed all:static
var Static embed.FS
