package repogov

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression (#21): an exempt file printed "(0 / 0)" whatever its size, so
// an exempt directory could grow with no run showing it.
func TestCheckDir_ExemptFileCountedWithReason(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs", "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/notes/long.md", strings.Repeat("x\n", 1600))
	write("small.md", "one\ntwo\n")
	cfg := Config{
		Default: 500,
		Rules:   []Rule{{Glob: "docs/notes/*.md", Limit: RuleLimit(0)}},
		Files:   map[string]int{"small.md": 0},
	}

	res, err := CheckDir(root, []string{".md"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Result{}
	for _, r := range res {
		got[r.Path] = r
	}

	long := got["docs/notes/long.md"]
	if long.Status != Skip || long.Lines != 1600 {
		t.Errorf("long.md = %+v, want SKIP with 1600 lines", long)
	}
	for _, want := range []string{`rules[0] (glob "docs/notes/*.md")`, "over the 500-line default"} {
		if !strings.Contains(long.Action, want) {
			t.Errorf("long.md Action = %q, want %q", long.Action, want)
		}
	}
	small := got["small.md"]
	if small.Status != Skip || small.Lines != 2 || !strings.Contains(small.Action, `files["small.md"]`) || strings.Contains(small.Action, "over the") {
		t.Errorf("small.md = %+v, want SKIP, 2 lines, exempt by files[\"small.md\"]", small)
	}

	sum := Summary(res)
	if strings.Contains(sum, "(0 / 0)") {
		t.Errorf("summary still prints (0 / 0):\n%s", sum)
	}
	if !strings.Contains(sum, "[SKIP] docs/notes/long.md (1600 lines) -- exempt (limit 0) by rules[0]") {
		t.Errorf("summary missing the exempt line count and reason:\n%s", sum)
	}
	if !Passed(res) {
		t.Error("exempt files must not fail the check")
	}
}

// Limit 0 is the documented way to silence a file that cannot be read, so
// counting exempt files must not turn a read error into a FAIL.
func TestCheckFileAt_UnreadableExemptStaysSkip(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone.md")
	cfg := Config{Files: map[string]int{"gone.md": 0}}
	res, err := checkFileAt(missing, "gone.md", cfg)
	if err != nil {
		t.Fatalf("exempt file read error must not surface: %v", err)
	}
	if res.Status != Skip || !strings.Contains(res.Action, "not counted") {
		t.Errorf("got %+v, want SKIP with a 'not counted' reason", res)
	}
}
