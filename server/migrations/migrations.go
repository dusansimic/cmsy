// Package migrations contains the SQL migrations of cmsy.
package migrations

import (
	"embed"
	"io/fs"
)

//go:embed platform/*.sql tenant/*.sql
var files embed.FS

// Platform returns the migrations of the schema "platform".
func Platform() (fs.FS, error) {
	return fs.Sub(files, "platform")
}

// Tenant returns the migrations of one tenant schema. They use names without a
// schema: the search_path selects the tenant.
func Tenant() (fs.FS, error) {
	return fs.Sub(files, "tenant")
}
