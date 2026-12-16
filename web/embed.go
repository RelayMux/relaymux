package webui

import (
	"embed"
	"io/fs"
)

// all:dist ensures compilation succeeds on fresh clones where only dist/.gitkeep exists,
// while automatically embedding the built Vite SPA after `pnpm run build`.
//
//go:embed all:dist
var embeddedDist embed.FS

// DistFS returns the filesystem rooted at web/dist.
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedDist, "dist")
}
