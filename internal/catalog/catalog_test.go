package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rafaelmgr12/storgo/internal/store"
)

var ctx = context.Background()

func open(t *testing.T, root string, want int) *Catalog {
	t.Helper()
	c, n, err := Open(ctx, root, store.NewObjectStore(filepath.Join(root, "storage")), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if n != want {
		t.Fatalf("unavailable %d want %d", n, want)
	}
	return c
}

func put(t *testing.T, c *Catalog, value string) string {
	t.Helper()
	id, err := c.objects.Put(strings.NewReader(value))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func set(t *testing.T, c *Catalog, id string, shared bool) {
	t.Helper()
	if err := c.Set(ctx, id, shared); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, c *Catalog) (ids []string, calls int) {
	t.Helper()
	cursor := ""
	for {
		p, err := c.List(ctx, cursor)
		if err != nil {
			t.Fatal(err)
		}
		calls++
		if calls > 10 || len(p.IDs) > 256 || p.IDs == nil {
			t.Fatal("unbounded or null page")
		}
		ids = append(ids, p.IDs...)
		if p.Next == "" {
			return
		}
		if len(p.IDs) != 256 || p.Next != p.IDs[255] || p.Next <= cursor {
			t.Fatal("cursor")
		}
		cursor = p.Next
	}
}

func TestPagesAndStartup(t *testing.T) {
	root := t.TempDir()
	c := open(t, root, 0)
	put(t, c, "private")
	var all []string
	for _, n := range []int{0, 1, 255, 256, 257, 512, 513} {
		for len(all) < n {
			id := put(t, c, fmt.Sprint(len(all)))
			set(t, c, id, true)
			all = append(all, id)
		}
		slices.Sort(all)
		got, calls := scan(t, c)
		if !slices.Equal(got, all) || calls != max(1, (n+255)/256) {
			t.Fatalf("n=%d calls=%d", n, calls)
		}
	}
	c.Close()
	c = open(t, root, 0)
	if got, _ := scan(t, c); !slices.Equal(got, all) {
		t.Fatal("reopen")
	}
	var plan string
	var x int
	err := c.db.QueryRow("EXPLAIN QUERY PLAN SELECT object_id FROM shared_objects WHERE available=1 AND object_id > ? ORDER BY object_id LIMIT ?", all[2], 257).Scan(&x, &x, &x, &plan)
	if err != nil || !strings.Contains(plan, "listed_objects") {
		t.Fatalf("%s %v", plan, err)
	}
}

func TestSelection(t *testing.T) {
	root := t.TempDir()
	c := open(t, root, 0)
	info, err := os.Stat(filepath.Join(root, "catalog.db"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	id := put(t, c, "")
	set(t, c, id, true)
	set(t, c, id, true)
	for key, want := range map[string]error{"bad": store.ErrInvalidObjectID, strings.Repeat("b", 64): store.ErrObjectNotFound} {
		if err := c.Set(ctx, key, true); !errors.Is(err, want) {
			t.Fatal(err)
		}
	}
	if _, err := c.List(ctx, "BAD"); !errors.Is(err, store.ErrInvalidObjectID) {
		t.Fatal(err)
	}
	path := filepath.Join(root, "storage", "objects", id[:2], id)
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(ctx, id, true); !errors.Is(err, store.ErrIntegrity) {
		t.Fatal(err)
	}
	c.Close()
	c = open(t, root, 1)
	if got, _ := scan(t, c); len(got) != 0 {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c = open(t, root, 0)
	if got, _ := scan(t, c); !slices.Equal(got, []string{id}) {
		t.Fatal(got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c = open(t, root, 1)
	set(t, c, id, false)
	set(t, c, id, false)
	if got, _ := scan(t, c); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSize(t *testing.T) {
	if testing.Short() {
		t.Skip("large objects")
	}
	c := open(t, t.TempDir(), 0)
	data := strings.Repeat("a", 64<<20)
	set(t, c, put(t, c, data), true)
	if err := c.Set(ctx, put(t, c, data+"b"), true); !errors.Is(err, store.ErrInvalidObjectSize) {
		t.Fatal(err)
	}
}

func TestFailClosed(t *testing.T) {
	for _, stmt := range []string{"PRAGMA user_version=2", "CREATE TABLE unexpected (n INTEGER)"} {
		root := t.TempDir()
		c := open(t, root, 0)
		if _, err := c.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
		c.Close()
		if _, _, err := Open(ctx, root, c.objects, c.maxSize); err == nil {
			t.Fatal(stmt)
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "catalog.db"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(ctx, root, nil, 1); err == nil {
		t.Fatal("invalid database")
	}
}

func TestLockedAndClosed(t *testing.T) {
	root := t.TempDir()
	c := open(t, root, 0)
	id := put(t, c, "a")
	lock, err := sql.Open("sqlite", filepath.Join(root, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = lock.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := c.Set(timeout, id, true); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = lock.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	set(t, c, id, true)
	c.Close()
	if _, err = c.List(ctx, ""); err == nil {
		t.Fatal("closed catalog reported empty")
	}
}

func TestCommitBoundary(t *testing.T) {
	if root := os.Getenv("STORGO_TEST_COMMIT_ROOT"); root != "" {
		c := open(t, root, 0)
		tx, err := c.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO shared_objects VALUES(?,1)", os.Getenv("STORGO_TEST_ID")); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("STORGO_TEST_COMMIT") == "true" {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(23)
	}
	for _, commit := range []bool{false, true} {
		root := t.TempDir()
		c := open(t, root, 0)
		id := put(t, c, "durable")
		c.Close()
		cmd := exec.Command(os.Args[0], "-test.run=^TestCommitBoundary$")
		cmd.Env = append(os.Environ(), "STORGO_TEST_COMMIT_ROOT="+root, "STORGO_TEST_ID="+id, fmt.Sprintf("STORGO_TEST_COMMIT=%t", commit))
		if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState.ExitCode() != 23 {
			t.Fatalf("%s %v", out, err)
		}
		c = open(t, root, 0)
		if ids, _ := scan(t, c); (len(ids) == 1) != commit {
			t.Fatal(ids)
		}
		set(t, c, id, true)
		if ids, _ := scan(t, c); len(ids) != 1 {
			t.Fatal(ids)
		}
	}
}

func TestChangesBetweenPages(t *testing.T) {
	c := open(t, t.TempDir(), 0)
	key := func(i int) string { return fmt.Sprintf("%064x", i) }
	add := func(i int) {
		t.Helper()
		if _, err := c.db.Exec("INSERT INTO shared_objects VALUES(?,1)", key(i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 257; i++ {
		add(2 * i)
	}
	p, err := c.List(ctx, "")
	if err != nil || p.Next != key(512) {
		t.Fatal(p.Next, err)
	}
	add(1)
	add(513)
	set(t, c, key(514), false)
	p, err = c.List(ctx, p.Next)
	if err != nil || !slices.Equal(p.IDs, []string{key(513)}) || p.Next != "" {
		t.Fatal(p, err)
	}
	if ids, _ := scan(t, c); len(ids) != 258 || ids[0] != key(1) {
		t.Fatal(ids)
	}
}

func TestCloseDuringPageQuery(t *testing.T) {
	c := open(t, t.TempDir(), 0)
	// Occupy the only connection. The page query must exit even when the
	// publisher shuts down before SQLite can supply a connection.
	conn, err := c.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := c.db.Stats().WaitCount
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.List(query, ""); done <- err }()
	for c.db.Stats().WaitCount == before {
		select {
		case <-query.Done():
			t.Fatal(query.Err())
		case <-time.After(time.Millisecond):
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || query.Err() != nil {
			t.Fatal(err)
		}
	case <-query.Done():
		t.Fatal(query.Err())
	}
}
