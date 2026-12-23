package replication

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

type fake struct {
	list  func(context.Context, string) (Page, error)
	fetch func(context.Context, string) error
}

func (f fake) List(c context.Context, s string) (Page, error) { return f.list(c, s) }
func (f fake) Fetch(c context.Context, s string) error        { return f.fetch(c, s) }

type localFunc func(string) (bool, error)

func (f localFunc) Has(id string) (bool, error) { return f(id) }

func TestCycleRecovery(t *testing.T) {
	var events []string
	var log bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cycles := 0
	have := map[string]bool{}
	source := fake{
		list: func(_ context.Context, s string) (Page, error) {
			events = append(events, "list:"+s)
			if s == "" {
				return Page{[]string{"private-id"}, "private-id"}, nil
			}
			if cycles == 0 {
				return Page{}, errors.New("secret failure")
			}
			return Page{IDs: []string{"last"}}, nil
		},
		fetch: func(_ context.Context, s string) error { events = append(events, "get:"+s); have[s] = true; return nil },
	}
	m := New(source, localFunc(func(id string) (bool, error) { return have[id], nil }), slog.New(slog.NewJSONHandler(&log, nil)))
	m.wait = func(_ context.Context, d time.Duration) {
		if d != 30*time.Second {
			t.Fatal(d)
		}
		events = append(events, "wait")
		cycles++
		if cycles == 2 {
			cancel()
		}
	}
	m.Run(ctx)
	want := []string{"list:", "get:private-id", "list:private-id", "wait", "list:", "list:private-id", "get:last", "wait"}
	if !slices.Equal(events, want) {
		t.Fatal(events)
	}
	if strings.Contains(log.String(), "private-id") || strings.Contains(log.String(), "secret") ||
		!strings.Contains(log.String(), `"outcome":"partial"`) || !strings.Contains(log.String(), `"outcome":"complete"`) ||
		!strings.Contains(log.String(), `"present":1,"received":1,"failed":0`) {
		t.Fatal(log.String())
	}
}

func TestCycleFailures(t *testing.T) {
	for _, tc := range []struct {
		name               string
		list, local, fetch error
		result             string
		downloads          int
	}{
		{"offline", errors.New("offline"), nil, nil, "unavailable", 0},
		{"protocol", ErrProtocol, nil, nil, "unavailable", 0},
		{"wrong publisher", ErrIdentity, nil, nil, "unavailable", 0},
		{"read failure", nil, errors.New("permission denied"), nil, "partial", 1},
		{"transfer", nil, nil, errors.New("disk"), "partial", 2},
		{"switched", nil, nil, ErrIdentity, "partial", 1},
		{"complete", nil, nil, nil, "complete", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			src := fake{
				list: func(context.Context, string) (Page, error) { return Page{IDs: []string{"a", "b"}}, tc.list },
				fetch: func(_ context.Context, id string) error {
					calls++
					if id == "a" {
						return tc.fetch
					}
					return nil
				},
			}
			local := localFunc(func(id string) (bool, error) {
				if id == "a" {
					return false, tc.local
				}
				return false, nil
			})
			s := New(src, local, nil).cycle(context.Background())
			if s.outcome != tc.result || calls != tc.downloads {
				t.Fatal(s, calls)
			}
		})
	}
}

func TestCancelCycle(t *testing.T) {
	for _, phase := range []string{"list", "fetch", "wait"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			block := func() { close(started); <-ctx.Done() }
			source := fake{
				list: func(context.Context, string) (Page, error) {
					if phase == "list" {
						block()
					}
					return Page{IDs: []string{"a"}}, ctx.Err()
				},
				fetch: func(context.Context, string) error {
					if phase == "fetch" {
						block()
					}
					return ctx.Err()
				},
			}
			m := New(source, localFunc(func(string) (bool, error) { return false, nil }), nil)
			m.wait = func(c context.Context, d time.Duration) { close(started); wait(c, d) }
			done := make(chan struct{})
			go func() { m.Run(ctx); close(done) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("never reached phase")
			}
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("did not exit")
			}
		})
	}
}
