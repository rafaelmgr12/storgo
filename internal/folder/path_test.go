package folder

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestValidPath(t *testing.T) {
	name255 := strings.Repeat("a", 255)
	path1024 := strings.Repeat(name255+"/", 3) + strings.Repeat("a", 253) + "/bb"
	if len(path1024) != 1024 {
		t.Fatalf("test path has %d bytes, want 1024", len(path1024))
	}
	tests := []struct {
		name, path string
		want       bool
	}{
		{"file", "report.pdf", true},
		{"nested", "docs/2026/report.pdf", true},
		{"hidden", ".config/app", true},
		{"accents and spaces", "relatórios/versão final.pdf", true},
		{"joined emoji", "\U0001F468\u200D\U0001F469.png", true},
		{"dots inside a name", "a..b/...", true},
		{"similar to reserved", ".storgo2/storgo", true},
		{"longest name", name255, true},
		{"longest path", path1024, true},

		{"empty", "", false},
		{"absolute", "/etc/passwd", false},
		{"parent", "../x", false},
		{"nested parent", "docs/../../x", false},
		{"current", "./x", false},
		{"empty component", "docs//x", false},
		{"trailing slash", "docs/", false},
		{"backslash", `docs\x`, false},
		{"NUL", "a\x00b", false},
		{"newline", "a\nb", false},
		{"delete", "a\x7fb", false},
		{"C1 control", "a\u0085b", false},
		{"invalid UTF-8", "a\xffb", false},
		{"long name", name255 + "a", false},
		{"long path", path1024 + "/c", false},

		{"state directory", ".storgo/id", false},
		{"nested state directory", "docs/.storgo/id", false},
		{"state directory in capitals", ".STORGO/id", false},
		{"state directory with long s", ".\u017ftorgo/id", false},
		{"state directory with invisible character", ".sto\u200crgo/id", false},
		{"conflict copy", "report.storgo-conflict-r3.pdf", false},
		{"local copy", "docs/report.Storgo-Local-r3-1a2b3c4d.pdf", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validPath(tt.path); got != tt.want {
				t.Errorf("validPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIgnoredName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{".DS_Store", true},
		{"._report.pdf", true},
		{"~$report.docx", true},
		{".~lock.report.odt#", true},
		{".notes.txt.swp", true},
		{"report.pdf", false},
		{".env", false},
		{"draft.tmp", false},
		{"notes.swp", false},
		{"DS_Store", false},
	}
	for _, tt := range tests {
		if got := ignoredName(tt.name); got != tt.want {
			t.Errorf("ignoredName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func FuzzValidPath(f *testing.F) {
	for _, seed := range []string{"docs/a.pdf", "../x", "/x", "a//b", ".storgo/id", "a\x00", `a\..\b`, "a/./b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, p string) {
		if !validPath(p) {
			return
		}
		if !filepath.IsLocal(p) || filepath.ToSlash(filepath.Clean(p)) != p {
			t.Errorf("validPath(%q) = true for a path that is not local and clean", p)
		}
		first, _, _ := strings.Cut(p, "/")
		if strings.EqualFold(first, stateDir) {
			t.Errorf("validPath(%q) = true inside the state directory", p)
		}
	})
}
