package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// -platform all failed every repository that does not use GitLab. Platforms
// reached through "all" are skipped when absent; one named alone is required.
func TestRun_PlatformAllSkipsAbsent(t *testing.T) {
	root := writeTempDir(t, map[string]string{"README.md": "# r\n", ".github/workflows/ci.yml": "x\n"})
	var stdout, stderr strings.Builder
	if code := run([]string{"-root", root, "-platform", "all", "layout"}, &stdout, &stderr); code != 0 {
		t.Errorf("-platform all: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	for name, want := range map[string]bool{"github": true, "root": true, "gitlab": false, "bitbucket": false} {
		if got := strings.Contains(stdout.String(), "Checking layout ("+name+")"); got != want {
			t.Errorf("%s checked = %v, want %v", name, got, want)
		}
	}
	// An explicit platform stays required next to -agent all.
	for _, args := range [][]string{{"-platform", "gitlab"}, {"-agent", "all", "-platform", "gitlab"}} {
		args = append([]string{"-root", root}, append(args, "layout")...)
		if code := run(args, &stdout, &stderr); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
}

// -json output is documented as arrays; an empty one printed null.
func TestRun_JSONEmptyResultsAreArrays(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := run([]string{"-root", t.TempDir(), "-json", "limits"}, &stdout, &stderr); code != 0 || strings.TrimSpace(stdout.String()) != "[]" {
		t.Errorf("limits: exit %d, output %q, want []", code, stdout.String())
	}
	stdout.Reset()
	root := writeTempDir(t, map[string]string{".cursor/rules/README.md": "x\n"})
	run([]string{"-root", root, "-agent", "cursor", "-json", "layout"}, &stdout, &stderr)
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout.String()), &out); err != nil {
		t.Fatal(err)
	}
	if string(out["cursor"]) != "[]" {
		t.Errorf("layout cursor = %s, want []", out["cursor"])
	}
}

// TestWebsiteListsEveryAgent keeps the agent table in site/index.html in step
// with the presets.
func TestWebsiteListsEveryAgent(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "site", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range allAgentSchemas() {
		if !strings.Contains(string(page), "<td><code>"+agent.name+"</code></td>") {
			t.Errorf("the agent table in site/index.html has no row for %q", agent.name)
		}
	}
}
