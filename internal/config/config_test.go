package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearEnv keeps the variables of the developer's shell out of a test.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"STORGO_DATA_DIR", "STORGO_HTTP_ADDR", "STORGO_P2P_ADDR",
		"STORGO_PUBLISH_CATALOG", "STORGO_PULL_FROM", "STORGO_PULL_ID",
		"STORGO_SYNC_SOURCE", "STORGO_SYNC_TO_ID", "STORGO_SYNC_DEST",
		"STORGO_SYNC_FROM", "STORGO_SYNC_FROM_ID", "STORGO_API_URL", "STORGO_API_TOKEN_FILE",
	} {
		t.Setenv(name, "")
	}
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "node.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadPrecedence(t *testing.T) {
	clearEnv(t)
	path := writeFile(t, `
data: file-data
http: 127.0.0.1:1
p2p: 127.0.0.1:2
publish_catalog: true
pull_from: file:7000
api: http://file:8080
api_token_file: file-token
`)
	t.Setenv("STORGO_HTTP_ADDR", "127.0.0.1:3")
	t.Setenv("STORGO_PUBLISH_CATALOG", "false")
	t.Setenv("STORGO_PULL_ID", "env-id")

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		DataDir: "file-data", HTTPAddr: "127.0.0.1:3", P2PAddr: "127.0.0.1:2",
		PullFrom: "file:7000", PullID: "env-id", APIURL: "http://file:8080",
		APITokenFile: "file-token",
	}
	if got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadReadsDefaultFileWhenPresent(t *testing.T) {
	clearEnv(t)
	t.Chdir(t.TempDir())
	got, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if got != Default() {
		t.Errorf("Load() without a file = %+v, want %+v", got, Default())
	}

	if err := os.WriteFile(DefaultFile, []byte("data: from-file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.DataDir = "from-file"
	if got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestSampleFileMatchesDefaults(t *testing.T) {
	clearEnv(t)
	got, err := Load("../../config.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	if got != Default() {
		t.Errorf("sample = %+v, want %+v", got, Default())
	}
}

func TestLoadRejectsInvalidFile(t *testing.T) {
	clearEnv(t)
	for name, tc := range map[string]struct{ content, want string }{
		"malformed":       {"data: [", "yaml"},
		"unknown key":     {"htp: 127.0.0.1:1", "htp"},
		"invalid boolean": {"publish_catalog: maybe", "publish_catalog"},
		"empty address":   {`http: ""`, "http"},
		"nested value":    {"p2p:\n  port: 7000", "p2p"},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeFile(t, tc.content)
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load(%q) error = %v, want the path and %q", tc.content, err, tc.want)
			}
		})
	}
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	if _, err := Load(missing); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("Load(missing) error = %v, want the path", err)
	}
}

func TestLoadReadsFolderSyncSettings(t *testing.T) {
	clearEnv(t)
	path := writeFile(t, "sync_source: /file\nsync_to_id: file-id\nsync_dest: /dest\nsync_from: file:1\nsync_from_id: from-id\n")
	t.Setenv("STORGO_SYNC_SOURCE", "/env")
	t.Setenv("STORGO_SYNC_FROM", "env:1")
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.SyncSource, want.SyncToID = "/env", "file-id"
	want.SyncDest, want.SyncFrom, want.SyncFromID = "/dest", "env:1", "from-id"
	if got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}
