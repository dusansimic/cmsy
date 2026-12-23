// Package migrations contains the SQL migrations of cmsy.
package migrations

import (
	"embed"
	"io/fs"
)

//go:embed platform/*.sql
var files embed.FS

// Platform returns the migrations of the schema "platform".
func Platform() (fs.FS, error) {
	return fs.Sub(files, "platform")
}
