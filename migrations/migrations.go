package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed sqlite/*.sql postgres/*.sql
var files embed.FS

// File represents a single ordered SQL migration script.
type File struct {
	Version string
	SQL     string
}

// ForDialect returns embedded SQL migrations sorted lexicographically by filename.
func ForDialect(dialect string) ([]File, error) {
	dir := strings.ToLower(strings.TrimSpace(dialect))
	switch dir {
	case "sqlite", "postgres":
	default:
		return nil, fmt.Errorf("unsupported migration dialect: %q", dialect)
	}

	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, fmt.Errorf("read %s migrations: %w", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	result := make([]File, 0, len(names))
	for _, name := range names {
		raw, err := fs.ReadFile(files, path.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("read migration %s/%s: %w", dir, name, err)
		}
		result = append(result, File{
			Version: name,
			SQL:     string(raw),
		})
	}
	return result, nil
}
