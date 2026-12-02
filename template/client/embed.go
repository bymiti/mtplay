// Package client embeds the built browser client so the game server ships
// as one binary.
package client

import (
	"embed"
	"io/fs"
)

// static holds static/dist once `npm run build` has run. The committed
// static/README.md keeps the pattern valid before that.
//
//go:embed all:static
var static embed.FS

// Dist returns the built client, rooted at its index.html. ok is false when
// the client has not been built.
func Dist() (dist fs.FS, ok bool) {
	sub, err := fs.Sub(static, "static/dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
