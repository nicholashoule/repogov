package repogov_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nicholashoule/repogov"
)

// linkDir makes link point at the directory target: a symlink, or on Windows
// a junction, which needs no privilege.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("cannot create a junction: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}
}

func layoutOf(t *testing.T, root string, schema repogov.LayoutSchema) []repogov.LayoutResult { //nolint:gocritic // test helper
	t.Helper()
	rs, err := repogov.CheckLayout(root, schema)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// A repository checked out in a directory named like a skip_dirs entry was
// not scanned at all, and passed. The entry still applies below the root.
func TestCheckDir_RootNamedLikeSkipDirIsScanned(t *testing.T) {
	for _, name := range repogov.DefaultConfig().SkipDirs {
		root := filepath.Join(t.TempDir(), name)
		writeFile(t, root, "README.md", strings.Repeat("x\n", 900))
		writeFile(t, root, name+"/nested.md", strings.Repeat("x\n", 900))
		rs, err := repogov.CheckDir(root, []string{".md"}, repogov.DefaultConfig())
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 1 || rs[0].Path != "README.md" || rs[0].Status != repogov.Fail {
			t.Errorf("root %q: results = %+v, want only README.md FAIL", name, rs)
		}
	}
}

// A root that is itself a link was not descended into, so every check passed
// without looking at a file. Links below the root are still not followed.
func TestChecks_LinkedRootIsScanned(t *testing.T) {
	base := t.TempDir()
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	writeFile(t, real, "README.md", strings.Repeat("x\n", 900))
	writeFile(t, real, ".agents/rules/bad.md", "no frontmatter\n")
	writeFile(t, base, "outside/secret.md", "x\n")
	linkDir(t, real, link)
	linkDir(t, filepath.Join(base, "outside"), filepath.Join(real, "inner"))

	rs, err := repogov.CheckDir(link, []string{".md"}, repogov.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range rs {
		paths = append(paths, r.Path)
	}
	if want := []string{".agents/rules/bad.md", "README.md"}; !slices.Equal(paths, want) || repogov.Passed(rs) {
		t.Errorf("paths = %v (passed %v), want %v and a failure", paths, repogov.Passed(rs), want)
	}
	if repogov.LayoutPassed(repogov.CheckAgentPitfalls(link)) {
		t.Error("pitfall checks must descend into a linked root")
	}
	if len(layoutOf(t, link, repogov.DefaultRootLayout())) == 0 {
		t.Error("the root layout must descend into a linked root")
	}
}

func TestDefaultConfig_SkipsNodeModules(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "node_modules/x/README.md", strings.Repeat("x\n", 900))
	rs, err := repogov.CheckDir(root, []string{".md"}, repogov.DefaultConfig())
	if err != nil || len(rs) != 0 {
		t.Errorf("results = %+v, %v; want node_modules skipped", rs, err)
	}
}

// The root preset applied its lowercase rule to every file of the
// subdirectories it only recognizes, so ordinary repositories failed.
func TestRootLayout_NamingAppliesToRootFilesOnly(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"docs/ADR.md", "docs/deep/API_AUDIT.md", "src/Main.java", "templates/AGENTS.md.tmpl", "Dockerfile", "Cargo.toml", "LICENSE.txt"} {
		writeFile(t, root, p, "x")
	}
	for _, r := range layoutOf(t, root, repogov.DefaultRootLayout()) {
		if r.Status == repogov.Fail {
			t.Errorf("ordinary file failed: %+v", r)
		}
	}
	writeFile(t, root, "Notes.md", "x")
	if repogov.LayoutPassed(layoutOf(t, root, repogov.DefaultRootLayout())) {
		t.Error("an uppercase file at the root itself must still fail")
	}
}

// The GitHub platform preset flagged Copilot's files, including the one its
// own init creates, as unexpected. Init must not seed or link rules/ either.
func TestGitHubLayout_RecognizesCopilotFiles(t *testing.T) {
	root := t.TempDir()
	created, err := repogov.InitLayout(root, repogov.DefaultGitHubLayout())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range created {
		if strings.HasPrefix(p, ".github/rules") || strings.HasPrefix(p, ".github/instructions") {
			t.Errorf("platform init must not create %s", p)
		}
	}
	assertFileNotContains(t, filepath.Join(root, "AGENTS.md"), ".github/rules/")
	assertFileNotContains(t, filepath.Join(root, ".github", "copilot-instructions.md"), ".github/rules")
	writeFile(t, root, ".github/rules/a.md", "x")
	writeFile(t, root, ".github/instructions/a.instructions.md", "x")
	for _, r := range layoutOf(t, root, repogov.DefaultGitHubLayout()) {
		if r.Status == repogov.Warn || r.Status == repogov.Fail {
			t.Errorf("Copilot file flagged: %+v", r)
		}
	}
}

// validate lists files findings in the same order on every run.
func TestValidateConfig_StableOrder(t *testing.T) {
	cfg := repogov.Config{Default: 500, Files: map[string]int{}}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		cfg.Files[n+".md"] = -1
	}
	for range 20 {
		var got []string
		for _, v := range repogov.ValidateConfig(cfg) {
			got = append(got, v.Field)
		}
		if len(got) != len(cfg.Files) || !slices.IsSorted(got) {
			t.Fatalf("findings not in sorted order: %v", got)
		}
	}
}

// Dirs keys use forward slashes; on Windows a nested key never matched.
func TestCheckLayout_NestedDirKey(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".x/a/b/f.md", "x")
	rs := layoutOf(t, root, repogov.LayoutSchema{Root: ".x", Dirs: map[string]repogov.DirRule{"a/b": {Glob: "*.md", Min: 1}}})
	if len(rs) != 1 || rs[0].Status != repogov.Pass {
		t.Errorf("results = %+v, want the minimum met and nothing unexpected", rs)
	}
}

func TestCheckLayout_FrontmatterKeys(t *testing.T) {
	schema := repogov.LayoutSchema{Root: ".x", Dirs: map[string]repogov.DirRule{"rules": {Glob: "*.md", Frontmatter: []string{"applyTo"}}}}
	long := strings.Repeat("a", 70_000)
	for name, tc := range map[string]struct {
		body, message string
		want          repogov.Status
	}{
		"plain":     {"---\napplyTo: x\n---\n", "present", repogov.Pass},
		"quoted":    {"---\n\"applyTo\": x\n---\n", "present", repogov.Pass},
		"nested":    {"---\nmeta:\n  applyTo: x\n---\n", "missing required", repogov.Fail},
		"long line": {"---\ndescription: " + long + "\napplyTo: x\n---\n", "present", repogov.Pass},
		"too long":  {"---\ndescription: " + strings.Repeat(long, 20) + "\napplyTo: x\n---\n", "error reading", repogov.Fail},
		"unclosed":  {"---\napplyTo: x\n", "not closed", repogov.Fail},
		"empty":     {"", "missing YAML frontmatter", repogov.Fail},
	} {
		root := t.TempDir()
		writeFile(t, root, ".x/rules/f.md", tc.body)
		rs := layoutOf(t, root, schema)
		if len(rs) != 1 || rs[0].Status != tc.want || !strings.Contains(rs[0].Message, tc.message) {
			t.Errorf("%s: results = %+v, want %s %q", name, rs, tc.want, tc.message)
		}
	}
}

func TestCheckLayout_DirectoryIsNotARequiredFile(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "GEMINI.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if repogov.LayoutPassed(layoutOf(t, root, repogov.DefaultGeminiLayout())) {
		t.Error("a directory named GEMINI.md must not satisfy the requirement")
	}
}

// A key written with a JSON escape crashed validate and misplaced the edit.
func TestConfigHints_EscapedKeys(t *testing.T) {
	p := writeTempFile(t, "repogov-config.json", `{"\u005fagent_hints": {"x": "y"}, "l\u0061nguage": "en-GB", "default": 300}`)
	if modified, err := repogov.ConfigHintsModified(p); err != nil || !modified {
		t.Errorf("ConfigHintsModified = %v, %v; want true", modified, err)
	}
	if changed, err := repogov.UpgradeConfigWithLanguage(p, "en-US"); err != nil || !changed {
		t.Fatalf("upgrade = %v, %v", changed, err)
	}
	cfg, err := repogov.LoadConfig(p)
	if err != nil || cfg.Language != "en-US" || cfg.Default != 300 {
		t.Errorf("after upgrade: %+v, %v", cfg, err)
	}
	if modified, err := repogov.ConfigHintsModified(p); err != nil || modified {
		t.Errorf("hints still modified after upgrade: %v, %v", modified, err)
	}
}

func TestYAMLConfig_CommentsAndQuotes(t *testing.T) {
	cfg := repogov.DefaultConfig()
	cfg.SkipDirs = []string{`a" # b`, `it's # x`, `tail\`, `plain # c`}
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := repogov.SaveConfig(p, cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := repogov.LoadConfig(p); err != nil || !slices.Equal(got.SkipDirs, cfg.SkipDirs) {
		t.Errorf("round trip = %q, %v; want %q", got.SkipDirs, err, cfg.SkipDirs)
	}
	p = writeTempFile(t, "c.yaml", "skip_dirs:\n  - don't # comment\n  - 'it''s # kept' # comment\n")
	if got, err := repogov.LoadConfig(p); err != nil || !slices.Equal(got.SkipDirs, []string{"don't", "it's # kept"}) {
		t.Errorf("skip_dirs = %q, %v", got.SkipDirs, err)
	}
}

// A bare "max_bytes:" silently disabled every byte limit; only [] does.
func TestYAMLConfig_BareMaxBytesKeepsDefaults(t *testing.T) {
	for body, want := range map[string]int{"max_bytes:\n": 24000, "max_bytes: []\n": 0} {
		cfg, err := repogov.LoadConfig(writeTempFile(t, "c.yaml", body))
		if err != nil {
			t.Fatal(err)
		}
		if got := repogov.ResolveByteLimit("AGENTS.md", cfg); got != want {
			t.Errorf("%q: byte limit = %d, want %d", body, got, want)
		}
	}
}
