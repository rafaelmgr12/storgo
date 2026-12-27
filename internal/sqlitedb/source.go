package sqlitedb

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/go_bindata"
)

// migrationSource gives golang-migrate directional names without renaming
// the embedded files shared with sqlc. Bindata reads each asset on demand.
func migrationSource(files fs.FS, paths []string) (source.Driver, error) {
	names := make([]string, len(paths))
	for i, p := range paths {
		base := path.Base(p)
		if !strings.HasPrefix(base, fmt.Sprintf("%04d_", i+1)) {
			return nil, fmt.Errorf("expected migration %04d, found %s", i+1, p)
		}
		names[i] = strings.TrimSuffix(base, ".sql") + ".up.sql"
		// Bindata silently ignores names its parser cannot recognize.
		if _, err := source.Parse(names[i]); err != nil {
			return nil, fmt.Errorf("invalid migration %s: %w", p, err)
		}
	}
	read := func(name string) ([]byte, error) {
		p := "migrations/" + strings.TrimSuffix(name, ".up.sql") + ".sql"
		return fs.ReadFile(files, p)
	}
	return bindata.WithInstance(bindata.Resource(names, read))
}

func readStep(src source.Driver, version int) (string, error) {
	r, _, err := src.ReadUp(uint(version))
	if err != nil {
		return "", err
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	return string(body), err
}
