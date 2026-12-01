// Package web holds the page, built into the binary.
package web

import _ "embed"

//go:embed index.html
var Index string
