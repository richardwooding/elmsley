// Package web holds the browser client, built from src/ into dist/ and
// embedded into the elmsley binary. dist/ is committed so that `go build`
// needs nothing else; after changing src/, run `go generate ./web`.
// TestDistUpToDate fails if dist/ is stale.
package web

//go:generate go run ./build/cmd

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

// Assets returns the built client: index.html and the files it loads.
func Assets() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is embedded at build time, so this cannot fail
	}
	return sub
}
