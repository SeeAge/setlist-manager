// Package ui embeds the web app (plain HTML, CSS and JavaScript, no build step).
package ui

import "embed"

// Files holds the web app.
//
//go:embed index.html manifest.webmanifest sw.js css js icons
var Files embed.FS
