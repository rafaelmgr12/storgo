// Package sqlitedb opens the private SQLite files of a node and migrates them.
package sqlitedb

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Open creates or opens the file at path, readable only by its owner. It uses
// one connection and syncs every commit. The caller closes the database.
func Open(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(f.Chmod(0600), f.Close()); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := u.Query()
	for _, setting := range []string{"busy_timeout(2000)", "journal_mode(DELETE)", "synchronous(FULL)"} {
		q.Add("_pragma", setting)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
