// Package datenmodell embeds the SQLite schema, so the server can create an empty database.
package datenmodell

import _ "embed"

// Schema is schema.sql.
//
//go:embed schema.sql
var Schema string

// Demo is a small made-up repertoire to try the editor without importing the Songbase.
//
//go:embed demo.sql
var Demo string
