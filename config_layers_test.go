package repogov_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nicholashoule/repogov"
)

func loadJSON(t *testing.T, body string) repogov.Config {
	t.Helper()
	cfg, err := repogov.LoadConfig(writeTempFile(t, "repogov-config.json", body))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The built-in limits are a layer under the user's: the user's files, the
// user's rules, the built-in files, the built-in rules, then default.
func TestLoadConfig_BuiltinLimitsLayerUnderUser(t *testing.T) {
	// Rules for one agent only: another agent's directory keeps its
	// built-in rule instead of falling back to default (the second-agent case).
	cfg := loadJSON(t, `{"default": 500, "rules": [{"glob": ".github/rules/*.md", "limit": 250}]}`)
	for path, want := range map[string]int{
		".github/rules/a.md":      250, // user rule
		".claude/rules/a.md":      300, // built-in rule, not default
		".claude/rules/memory.md": 200, // built-in file entry outranks built-in rule
		"docs/a.md":               500, // default
	} {
		if got := repogov.ResolveLimit(path, cfg); got != want {
			t.Errorf("ResolveLimit(%s) = %d, want %d", path, got, want)
		}
	}

	// A rule the user wrote outranks a built-in per-file limit, and validate
	// does not warn about built-in entries the user never wrote.
	cfg = loadJSON(t, `{"rules": [{"glob": "AGENTS.md", "limit": 400}, {"glob": ".claude/rules/*.md", "limit": 100}]}`)
	for path, want := range map[string]int{"AGENTS.md": 400, ".claude/rules/memory.md": 100, ".claude/CLAUDE.md": 200} {
		if got := repogov.ResolveLimit(path, cfg); got != want {
			t.Errorf("ResolveLimit(%s) = %d, want %d", path, got, want)
		}
	}
	for _, v := range repogov.ValidateConfig(cfg) {
		t.Errorf("unexpected violation for a valid config: %+v", v)
	}

	// The user's rule wins where both match, and no duplicate glob is added.
	cfg = loadJSON(t, `{"rules": [{"glob": ".claude/rules/*.md", "limit": 120}]}`)
	if got := repogov.ResolveLimit(".claude/rules/a.md", cfg); got != 120 {
		t.Errorf("user rule lost to the built-in: %d", got)
	}
	seen := map[string]int{}
	for _, r := range cfg.Rules {
		seen[r.Glob]++
		if seen[r.Glob] > 1 {
			t.Errorf("duplicate glob %q after layering", r.Glob)
		}
	}

	// max_bytes layers the same way.
	cfg = loadJSON(t, `{"max_bytes": [{"glob": "AGENTS.md", "limit": 50000}]}`)
	if a, g := repogov.ResolveByteLimit("AGENTS.md", cfg), repogov.ResolveByteLimit("GEMINI.md", cfg); a != 50000 || g != 24000 {
		t.Errorf("byte limits AGENTS.md=%d GEMINI.md=%d, want 50000 and the built-in 24000", a, g)
	}
}

// An explicit empty list still opts out of the built-in rules entirely.
func TestLoadConfig_EmptyListOptsOutOfBuiltins(t *testing.T) {
	cfg := loadJSON(t, `{"default": 500, "rules": [], "max_bytes": []}`)
	if got := repogov.ResolveLimit(".claude/rules/a.md", cfg); got != 500 {
		t.Errorf("rules: [] should leave only default, got %d", got)
	}
	if got := repogov.ResolveByteLimit("AGENTS.md", cfg); got != 0 {
		t.Errorf("max_bytes: [] should disable byte limits, got %d", got)
	}
}

// Regression (second agent): init for Copilot writes a config with only the
// Copilot rule; after init for Claude, a Claude rule file over the Claude
// limit must fail instead of passing against the default.
func TestInit_SecondAgentKeepsItsBuiltinRules(t *testing.T) {
	root := t.TempDir()
	if _, err := repogov.InitLayout(root, repogov.DefaultCopilotLayout()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(root, ".github", "repogov-config.json"))
	if _, err := repogov.InitLayout(root, repogov.DefaultClaudeLayout()); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(root, ".github", "repogov-config.json"))
	if !bytes.Equal(before, after) {
		t.Error("init for a second agent must not edit the existing config")
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "rules", "big.md"), []byte(strings.Repeat("x\n", 400)), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := repogov.LoadConfig(repogov.FindConfig(root))
	if err != nil {
		t.Fatal(err)
	}
	res, err := repogov.CheckDir(root, cfg.IncludeExts, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Path == ".claude/rules/big.md" && (r.Status != repogov.Fail || r.Limit != 300) {
			t.Errorf("big.md = %+v, want FAIL against the Claude rule limit 300", r)
		}
	}
}
