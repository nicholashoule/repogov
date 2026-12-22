// Command repogov is a CLI tool for auditing repository file lengths and
// directory layout conventions.
//
// Usage:
//
//	repogov [flags] <subcommand> [flags]
//
// Flags may appear before or after the subcommand.
//
// Subcommands:
//
//	limits         Check file line counts against configured limits.
//	layout         Validate directory structure against a platform preset.
//	init           Scaffold the platform directory structure.
//	validate       Validate the configuration file and report issues.
//	update-config  Add or refresh the _agent_hints block (and, with -language, the language key) in the JSON or YAML config.
//	all            Run both limits and layout checks.
//	version        Print version and exit.
//
// Flags:
//
//	-config <path>        Path to config file (default: auto-discovered; an explicit path that does not exist is an error)
//	-root <dir>           Repository root directory (default: . walked up to the git root; an explicit -root is used as given)
//	-exts .md,.mdc        Extension filter override; default from config include_exts; use "all" to scan every type
//	-agent <name[,name…]>  AI agent preset(s): copilot, cursor, windsurf, claude, kiro, gemini, continue, cline, roocode, jetbrains, zed, or all
//	-platform <name[,name…]>  Repository platform preset(s): github, gitlab, bitbucket, root, auto, or all
//	-language <tag>       Prose language (BCP 47 tag, e.g. en-US) for init and update-config
//	-descriptive          Use *.instructions.md naming convention for seeded files (overrides config descriptive_names)
//	-seed                 Seed missing template files into existing directories without overwriting (init only)
//	-quiet                Suppress output; exit code only
//	-json                 Output results as JSON
//
// Exit codes: 0 all checks passed; 1 one or more checks failed; 2 usage or
// configuration error.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/nicholashoule/repogov"
)

// version is set at build time via -ldflags.
var version = "dev"

// effectiveVersion returns the version string for the version subcommand.
// The -ldflags value takes precedence when set; otherwise the module version
// from the Go build info is used, so installs via `go install ...@vX.Y.Z`
// self-report their tag without any build flags. Local source builds
// (`go run`, `go build`) fall back to "dev".
func effectiveVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return version
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the testable entry point. It parses args, dispatches to the
// appropriate subcommand, and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("repogov", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		configPath  string
		root        string
		exts        string
		agent       string
		platform    string
		language    string
		quiet       bool
		jsonOut     bool
		descriptive bool
		seed        bool
	)

	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `Usage: repogov [flags] <subcommand> [flags]

Subcommands:
  all            Run both limits and layout checks (default)
  limits         Check file line counts against configured limits
  layout         Validate directory structure against a platform preset
  init           Scaffold the platform directory structure
  validate       Validate the configuration file and report issues
  update-config  Add or refresh the _agent_hints block in the JSON or YAML config
                 (with -language, also set the language key)
  version        Print version and exit

Exit codes: 0 all checks passed, 1 a check failed, 2 usage or config error.

Flags (accepted before or after the subcommand):
`)
		fs.PrintDefaults()
		fmt.Fprintf(fs.Output(), `
Examples:
  # Run all checks (limits + layout) for Copilot
  repogov -root . -agent copilot

  # Check line limits only
  repogov -root . limits

  # Check layout only for a specific agent
  repogov -root . -agent cursor layout

  # Scaffold Copilot + Windsurf support
  repogov -root . -agent copilot,windsurf init

  # Check root-level layout (README, LICENSE, CONTRIBUTING, etc.)
  repogov -root . -platform root layout

  # Check GitHub platform layout
  repogov -root . -platform github layout

  # Check GitLab layout
  repogov -root . -platform gitlab layout

  # Auto-detect platforms (omit -platform to detect from repo markers)
  repogov -root . -platform auto layout

  # Use a custom config file
  repogov -root . -config path/to/config.json limits

  # Scan all file types (not just .md/.mdc)
  repogov -root . -exts all limits

  # Validate the config file
  repogov -root . validate

  # Output results as JSON
  repogov -root . -json limits
`)
	}

	fs.StringVar(&configPath, "config", "", "path to config file (JSON or YAML; auto-discovered if omitted)")
	fs.StringVar(&root, "root", ".", "repository root directory")
	fs.StringVar(&exts, "exts", "", "comma-separated extension filter override (default: from config include_exts; use \"all\" to scan every file type)")
	fs.StringVar(&agent, "agent", "", "AI agent preset(s): copilot, cursor, windsurf, claude, kiro, gemini, continue, cline, roocode, jetbrains, zed, all, or comma-separated list")
	fs.StringVar(&platform, "platform", "", "repository platform preset(s): github, gitlab, bitbucket, root, all, auto (auto-detect from repository), or comma-separated list")
	fs.BoolVar(&quiet, "quiet", false, "suppress output; exit code only")
	fs.BoolVar(&jsonOut, "json", false, "output results as JSON")
	fs.BoolVar(&descriptive, "descriptive", false, "use *.instructions.md naming convention for seeded files (overrides config descriptive_names)")
	fs.BoolVar(&seed, "seed", false, "seed missing template files into existing directories without overwriting (init only)")
	fs.StringVar(&language, "language", "", "prose language of the repository as a BCP 47 tag (e.g. en-US, en-GB, pt-BR): init writes it into a new config and states it in scaffolded agent files; update-config sets it in the existing config")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	// Allow extra agent/platform names as positional args before the subcommand so that
	//   repogov -agent windsurf copilot init
	// is equivalent to
	//   repogov -agent windsurf,copilot init
	remaining := fs.Args()
	for len(remaining) > 0 && (isKnownAgentName(remaining[0]) || isKnownPlatformName(remaining[0])) {
		name := remaining[0]
		if isKnownPlatformName(name) {
			if platform == "" {
				platform = name
			} else {
				platform += "," + name
			}
		} else {
			if agent == "" {
				agent = name
			} else {
				agent += "," + name
			}
		}
		remaining = remaining[1:]
	}

	sub := ""
	if len(remaining) > 0 {
		sub = remaining[0]
		// Flags may also follow the subcommand (repogov limits -json); parse
		// them with the same FlagSet so they are never silently dropped.
		if err := fs.Parse(remaining[1:]); err != nil {
			return 2
		}
		if extra := fs.Args(); len(extra) > 0 {
			fmt.Fprintf(stderr, "unexpected argument %q after subcommand %q; flags may come before or after the subcommand, but only one subcommand is allowed\n", extra[0], sub)
			fmt.Fprintf(stderr, "usage: repogov [flags] <limits|layout|init|validate|update-config|all|version> [flags]\n")
			return 2
		}
	}
	if sub == "" {
		sub = "all"
	}

	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	// Auto-detect the git repository root only when -root was not given.
	// This prevents the tool from scaffolding inside a subdirectory (e.g.
	// .github/ or .gitlab/) when the user runs it from there; an explicit
	// -root is honored as given (made absolute), never walked up.
	if explicit["root"] {
		root = absRoot(root)
	} else {
		root = resolveRoot(root)
	}

	// An explicit -config must exist: falling back to defaults would make
	// every check run against a configuration the user did not ask for.
	if sub != "version" {
		if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
			return code
		}
	}

	if explicit["language"] && sub != "init" && sub != "update-config" {
		fmt.Fprintf(stderr, "-language applies only to init and update-config, not %q; set the language key in the config instead\n", sub)
		return 2
	}

	switch sub {
	case "version":
		fmt.Fprintln(stdout, "repogov", effectiveVersion())
		return 0
	case "init":
		return runInitWithLanguage(root, configPath, agent, platform, language, quiet, jsonOut, descriptive, seed, stdout, stderr)
	case "update-config":
		return runUpdateConfig(root, configPath, language, quiet, stdout, stderr)
	case "validate":
		return runValidate(root, configPath, quiet, jsonOut, stdout, stderr)
	case "limits":
		return runLimits(root, configPath, exts, false, quiet, jsonOut, stdout, stderr)
	case "layout":
		// Default to checking all agents when none is specified.
		if agent == "" && platform == "" {
			agent = "all"
		}
		return runLayout(root, configPath, agent, platform, quiet, jsonOut, stdout, stderr)
	case "all":
		// Default to checking all agents when none is specified.
		effectiveAgent := agent
		if effectiveAgent == "" && platform == "" {
			effectiveAgent = "all"
		}
		// Print config preamble once before any checks.
		if !quiet && !jsonOut {
			cfgPath := resolveConfigPath(root, configPath)
			printConfigSource(root, cfgPath, configPath, stdout)
		}
		// Logical order: layout first (validates required files exist),
		// then limits (checks content of those files).
		code := 0
		if c := runLayout(root, configPath, effectiveAgent, platform, quiet, jsonOut, stdout, stderr); c != 0 {
			code = c
		}
		if c := runLimits(root, configPath, exts, true, quiet, jsonOut, stdout, stderr); c != 0 {
			code = c
		}
		return code
	default:
		fmt.Fprintf(stderr, "unknown subcommand: %s\n", sub)
		fmt.Fprintf(stderr, "usage: repogov [flags] <limits|layout|init|validate|update-config|all|version>\n")
		return 2
	}
}

// checkExplicitConfig reports exit code 2 (with the reason on stderr) when
// configPath was given explicitly but does not name an existing file. An
// omitted -config is auto-discovered and may legitimately be absent
// (defaults apply); an explicit one must not silently fall back to defaults.
func checkExplicitConfig(root, configPath string, stderr io.Writer) int {
	if configPath == "" {
		return 0
	}
	p := resolveConfigPath(root, configPath)
	info, err := os.Stat(p)
	switch {
	case os.IsNotExist(err):
		fmt.Fprintf(stderr, "error: config file %s not found (given by -config); check the path, or omit -config to auto-discover repogov-config.json\n", p)
		return 2
	case err != nil:
		fmt.Fprintf(stderr, "error: cannot read config file %s (given by -config): %v\n", p, err)
		return 2
	case info.IsDir():
		fmt.Fprintf(stderr, "error: -config %s is a directory; pass the path of a repogov-config.json or .yaml file\n", p)
		return 2
	}
	return 0
}

// resolveConfigPath returns the absolute config file path to use.
// If configPath is explicit and relative, it is joined to root.
// If empty, standard locations are searched and a default is returned.
func resolveConfigPath(root, configPath string) string {
	if configPath != "" {
		if !isAbsolute(configPath) {
			return filepath.Join(root, configPath)
		}
		return configPath
	}
	if found := repogov.FindConfig(root); found != "" {
		return found
	}
	return filepath.Join(root, ".github", "repogov-config.json")
}

func runLimits(root, configPath, exts string, suppressConfig, quiet, jsonOut bool, stdout, stderr io.Writer) int {
	if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
		return code
	}
	cfgPath := resolveConfigPath(root, configPath)

	cfg, err := repogov.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}

	var extList []string
	// CLI -exts flag takes highest precedence.
	if exts != "" {
		// The sentinel value "all" skips extension filtering entirely.
		if strings.ToLower(strings.TrimSpace(exts)) != "all" {
			for _, e := range strings.Split(exts, ",") {
				e = strings.TrimSpace(e)
				if e != "" {
					if !strings.HasPrefix(e, ".") {
						e = "." + e
					}
					extList = append(extList, e)
				}
			}
		}
		// "all" -> extList remains nil (no filter)
	} else {
		// No CLI flag: use include_exts from config.
		// An empty cfg.IncludeExts means scan all files.
		for _, e := range cfg.IncludeExts {
			e = strings.TrimSpace(e)
			if e != "" {
				if !strings.HasPrefix(e, ".") {
					e = "." + e
				}
				extList = append(extList, e)
			}
		}
	}

	results, err := repogov.CheckDir(root, extList, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error scanning directory: %v\n", err)
		return 2
	}

	if jsonOut {
		if results == nil {
			results = []repogov.Result{} // documented as an array, never null
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(results) //nolint:errcheck
		if !repogov.Passed(results) {
			return 1
		}
		return 0
	}

	if !quiet {
		if !suppressConfig {
			printConfigSource(root, cfgPath, configPath, stdout)
		}
		fmt.Fprintln(stdout, "Checking limits...")
		fmt.Fprintln(stdout)
		fmt.Fprint(stdout, repogov.Summary(results))
	}

	if !repogov.Passed(results) {
		return 1
	}
	return 0
}

// printConfigSource prints the config check section in the same
// [STATUS] results + labeled footer format used by Layout and Limits.
func printConfigSource(root, activePath, explicit string, stdout io.Writer) {
	rel := func(p string) string {
		if r, err := filepath.Rel(root, p); err == nil {
			return filepath.ToSlash(r)
		}
		return filepath.ToSlash(p)
	}

	fmt.Fprintln(stdout, "Checking config...")
	fmt.Fprintln(stdout)

	// If the user supplied an explicit path, just report it as active.
	if explicit != "" {
		fmt.Fprintf(stdout, "  [PASS] %s (active, explicit)\n", rel(activePath))
		fmt.Fprintf(stdout, "\nConfig: 1 checks | 1 pass | 0 warn | 0 fail | 0 info\n\n")
		return
	}

	all := repogov.FindAllConfigs(root)
	if len(all) == 0 {
		fmt.Fprintf(stdout, "  [WARN] no config file found -- using defaults\n")
		fmt.Fprintf(stdout, "\nConfig: 1 checks | 0 pass | 1 warn | 0 fail | 0 info\n\n")
		return
	}

	pass, info := 0, 0
	for i, p := range all {
		if i == 0 {
			fmt.Fprintf(stdout, "  [PASS] %s (active)\n", rel(p))
			pass++
		} else {
			fmt.Fprintf(stdout, "  [INFO] %s (overridden by %s)\n", rel(p), rel(all[0]))
			info++
		}
	}
	fmt.Fprintf(stdout, "\nConfig: %d checks | %d pass | 0 warn | 0 fail | %d info\n\n",
		len(all), pass, info)
}

// filterConfigInfos removes [Info] layout results for config files.
// Config files are separately reported by printConfigSource, so
// listing them again as "optional file present" is redundant.
func filterConfigInfos(root string, results []repogov.LayoutResult) []repogov.LayoutResult {
	allConfigs := repogov.FindAllConfigs(root)
	if len(allConfigs) == 0 {
		return results
	}
	configPaths := make(map[string]bool, len(allConfigs))
	for _, cp := range allConfigs {
		if rel, err := filepath.Rel(root, cp); err == nil {
			configPaths[filepath.ToSlash(rel)] = true
		}
	}
	filtered := make([]repogov.LayoutResult, 0, len(results))
	for _, r := range results {
		if r.Status == repogov.Info && configPaths[r.Path] {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered
}

// anyRequiredFileExists reports whether at least one of the given required
// files exists under root. Used to decide whether a file-only schema
// (Root == ".") should be included in an "all" layout run.
func anyRequiredFileExists(root string, required []string) bool {
	for _, f := range required {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); err == nil {
			return true
		}
	}
	return false
}

// platformAbsent reports whether the repository does not use p, so a layout
// run over "all" skips it instead of failing. The root preset always applies.
func platformAbsent(root string, p *platformEntry) bool {
	switch {
	case p.schema.Root != ".":
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(p.schema.Root)))
		return os.IsNotExist(err)
	case len(p.schema.Required) > 0:
		return !anyRequiredFileExists(root, p.schema.Required)
	case p.name == "bitbucket":
		return !slices.Contains(repogov.DetectPlatforms(root), p.name)
	}
	return false
}

// platformEntry pairs a platform name with its layout schema.
type platformEntry struct {
	name   string
	schema repogov.LayoutSchema
	// fromAll marks an entry whose flag value holds "all": it is skipped by
	// layout when the repository does not use the platform.
	fromAll bool
}

// isKnownAgentName reports whether s is a recognized AI agent name.
// "all" is intentionally excluded because it is also a subcommand
// keyword; it is handled separately in run.
func isKnownAgentName(s string) bool {
	switch strings.ToLower(s) {
	case "copilot", "cursor", "windsurf", "claude", "kiro", "gemini", "continue", "cline", "roocode", "jetbrains", "zed":
		return true
	}
	return false
}

// listContainsAll reports whether the comma-separated flag value contains
// the entry "all" (case-insensitive, whitespace-tolerant).
func listContainsAll(flagValue string) bool {
	for _, raw := range strings.Split(flagValue, ",") {
		if strings.EqualFold(strings.TrimSpace(raw), "all") {
			return true
		}
	}
	return false
}

// isKnownPlatformName reports whether s is a recognized repository platform name.
func isKnownPlatformName(s string) bool {
	switch strings.ToLower(s) {
	case "github", "gitlab", "bitbucket", "root", "auto":
		return true
	}
	return false
}

// allAgentSchemas returns all AI agent platforms in a stable order.
func allAgentSchemas() []platformEntry {
	return []platformEntry{
		{"copilot", repogov.DefaultCopilotLayout(), true},
		{"cursor", repogov.DefaultCursorLayout(), true},
		{"windsurf", repogov.DefaultWindsurfLayout(), true},
		{"claude", repogov.DefaultClaudeLayout(), true},
		{"kiro", repogov.DefaultKiroLayout(), true},
		{"gemini", repogov.DefaultGeminiLayout(), true},
		{"continue", repogov.DefaultContinueLayout(), true},
		{"cline", repogov.DefaultClineLayout(), true},
		{"roocode", repogov.DefaultRooCodeLayout(), true},
		{"jetbrains", repogov.DefaultJetBrainsLayout(), true},
		{"zed", repogov.DefaultZedLayout(), true},
	}
}

// allRepoSchemas returns all repository platform schemas in a stable order.
func allRepoSchemas() []platformEntry {
	return []platformEntry{
		{"bitbucket", repogov.DefaultBitbucketLayout(), true},
		{"github", repogov.DefaultGitHubLayout(), true},
		{"gitlab", repogov.DefaultGitLabLayout(), true},
		{"root", repogov.DefaultRootLayout(), true},
	}
}

// resolvePlatform returns the schema for a named agent or platform, or an
// error message for unknown names. For "all" it returns a zero-value schema
// and an empty message; callers expand "all" themselves.
func resolvePlatform(name string) (repogov.LayoutSchema, string) {
	switch strings.ToLower(name) {
	case "copilot":
		return repogov.DefaultCopilotLayout(), ""
	case "cursor":
		return repogov.DefaultCursorLayout(), ""
	case "windsurf":
		return repogov.DefaultWindsurfLayout(), ""
	case "claude":
		return repogov.DefaultClaudeLayout(), ""
	case "kiro":
		return repogov.DefaultKiroLayout(), ""
	case "gemini":
		return repogov.DefaultGeminiLayout(), ""
	case "continue":
		return repogov.DefaultContinueLayout(), ""
	case "cline":
		return repogov.DefaultClineLayout(), ""
	case "roocode":
		return repogov.DefaultRooCodeLayout(), ""
	case "jetbrains":
		return repogov.DefaultJetBrainsLayout(), ""
	case "zed":
		return repogov.DefaultZedLayout(), ""
	case "github":
		return repogov.DefaultGitHubLayout(), ""
	case "gitlab":
		return repogov.DefaultGitLabLayout(), ""
	case "bitbucket":
		return repogov.DefaultBitbucketLayout(), ""
	case "root":
		return repogov.DefaultRootLayout(), ""
	case "all":
		return repogov.LayoutSchema{}, ""
	}
	if isKnownPlatformName(name) {
		return repogov.LayoutSchema{}, "\"" + name + "\" is a repository platform -- use -platform " + name + " instead of -agent"
	}
	return repogov.LayoutSchema{}, "unknown agent: " + name + " (use -agent for AI agents or -platform for github/gitlab/bitbucket/root)"
}

// collectSchemas builds a unified list of platformEntry items from the
// -agent and -platform flag values. "all" on -agent expands to all AI
// agents; "all" on -platform expands to all repo platforms; "auto" on
// -platform auto-detects platforms from repo markers (e.g. .github/,
// .gitlab/, bitbucket-pipelines.*).
func collectSchemas(root, agentFlag, platformFlag string, stderr io.Writer) ([]platformEntry, int) {
	var entries []platformEntry
	allAgents, allPlatforms := listContainsAll(agentFlag), listContainsAll(platformFlag)

	// Parse -agent names.
	if agentFlag != "" {
		for _, raw := range strings.Split(agentFlag, ",") {
			name := strings.TrimSpace(strings.ToLower(raw))
			if name == "" {
				continue
			}
			if name == "all" {
				entries = append(entries, allAgentSchemas()...)
				continue
			}
			// Friendly error if a platform name is passed via -agent.
			if isKnownPlatformName(name) {
				fmt.Fprintf(stderr, "%q is a repository platform -- use -platform %s instead of -agent\n", name, name)
				return nil, 2
			}
			schema, errMsg := resolvePlatform(name)
			if errMsg != "" {
				fmt.Fprintln(stderr, errMsg)
				return nil, 2
			}
			entries = append(entries, platformEntry{name, schema, allAgents})
		}
	}

	// Parse -platform names.
	if platformFlag != "" {
		for _, raw := range strings.Split(platformFlag, ",") {
			name := strings.TrimSpace(strings.ToLower(raw))
			if name == "" {
				continue
			}
			if name == "all" {
				entries = append(entries, allRepoSchemas()...)
				continue
			}
			if name == "auto" {
				detected := repogov.DetectPlatforms(root)
				for _, d := range detected {
					schema, _ := resolvePlatform(d)
					entries = append(entries, platformEntry{d, schema, allPlatforms})
				}
				continue
			}
			if isKnownAgentName(name) {
				fmt.Fprintf(stderr, "%q is an AI agent -- use -agent %s instead of -platform\n", name, name)
				return nil, 2
			}
			schema, errMsg := resolvePlatform(name)
			if errMsg != "" {
				fmt.Fprintln(stderr, errMsg)
				return nil, 2
			}
			entries = append(entries, platformEntry{name, schema, allPlatforms})
		}
	}

	// De-duplicate by name, preserving first-seen order.
	seen := make(map[string]struct{}, len(entries))
	deduped := entries[:0]
	for i := range entries {
		if _, ok := seen[entries[i].name]; !ok {
			seen[entries[i].name] = struct{}{}
			deduped = append(deduped, entries[i])
		}
	}

	return deduped, 0
}

func runLayout(root, configPath, agentFlag, platformFlag string, quiet, jsonOut bool, stdout, stderr io.Writer) int {
	// Load config to check SkipFrontmatter.
	if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
		return code
	}
	cfgPath := resolveConfigPath(root, configPath)
	cfg, err := repogov.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}

	entries, code := collectSchemas(root, agentFlag, platformFlag, stderr)
	if code != 0 {
		return code
	}

	// -platform auto can legitimately resolve to nothing (no repo markers).
	// Say so instead of exiting silently, which reads like a passing check.
	if len(entries) == 0 {
		if !quiet && !jsonOut {
			fmt.Fprintln(stdout, "No platforms detected -- nothing to check.")
		}
	}

	// "all" is honored anywhere in a comma-separated list (e.g.
	// -agent all,claude), not just as the sole value.
	isAll := listContainsAll(agentFlag) || (agentFlag == "" && platformFlag == "")

	if jsonOut {
		out := make(map[string]interface{})
		code := 0
		for i := range entries {
			p := &entries[i]
			if p.fromAll && platformAbsent(root, p) {
				continue
			}
			schema := p.schema
			if cfg.SkipFrontmatter {
				schema = repogov.StripFrontmatter(schema)
			}
			results, err := repogov.CheckLayout(root, schema)
			if err != nil {
				fmt.Fprintf(stderr, "error checking %s layout: %v\n", p.name, err)
				return 2
			}
			// The Claude layout additionally gets a read-only settings audit
			// (duplicate/redundant/conflicting permission rules). repogov
			// never creates or modifies settings files.
			if p.schema.Root == ".claude" {
				results = append(results, repogov.CheckClaudeSettings(root)...)
			}
			if results == nil {
				results = []repogov.LayoutResult{} // an array, never null
			}
			out[p.name] = results
			if !repogov.LayoutPassed(results) {
				code = 1
			}
		}
		// Agent-pitfall checks: configuration an agent silently ignores.
		if wantPitfalls(agentFlag, isAll) {
			if pf := repogov.CheckAgentPitfalls(root); len(pf) > 0 {
				out["pitfalls"] = pf
				if !repogov.LayoutPassed(pf) {
					code = 1
				}
			}
		}
		// AGENTS.md: the prose-language WARN and the Context-marker INFO.
		if lr := agentsMdResults(root, cfg.Language); len(lr) > 0 {
			out["agents_md"] = lr
			if !repogov.LayoutPassed(lr) {
				code = 1
			}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out) //nolint:errcheck
		return code
	}

	code = 0
	for i := range entries {
		p := &entries[i]
		if p.fromAll && platformAbsent(root, p) {
			continue
		}
		schema := p.schema
		if cfg.SkipFrontmatter {
			schema = repogov.StripFrontmatter(schema)
		}
		results, err := repogov.CheckLayout(root, schema)
		if err != nil {
			fmt.Fprintf(stderr, "error checking %s layout: %v\n", p.name, err)
			return 2
		}
		// The Claude layout additionally gets a read-only settings audit
		// (duplicate/redundant/conflicting permission rules). repogov never
		// creates or modifies settings files.
		if p.schema.Root == ".claude" {
			results = append(results, repogov.CheckClaudeSettings(root)...)
		}
		if !quiet {
			fmt.Fprintf(stdout, "Checking layout (%s)...\n\n", p.name)
			fmt.Fprint(stdout, repogov.LayoutSummary(filterConfigInfos(root, results)))
		}
		if !repogov.LayoutPassed(results) {
			code = 1
		}
	}
	// Agent-pitfall checks: configuration an agent silently ignores (e.g.
	// Cursor drops plain .md rules; Antigravity drops rules with invalid
	// frontmatter). Printed only when a relevant directory exists.
	if wantPitfalls(agentFlag, isAll) {
		if pf := repogov.CheckAgentPitfalls(root); len(pf) > 0 {
			if !quiet {
				fmt.Fprintln(stdout)
				fmt.Fprintln(stdout, "Checking agent pitfalls (silently ignored config)...")
				fmt.Fprintln(stdout)
				fmt.Fprint(stdout, repogov.LayoutSummary(pf))
			}
			if !repogov.LayoutPassed(pf) {
				code = 1
			}
		}
	}
	// AGENTS.md: the prose-language WARN and the Context-marker INFO.
	if lr := agentsMdResults(root, cfg.Language); len(lr) > 0 {
		if !quiet {
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "Checking AGENTS.md...")
			fmt.Fprintln(stdout)
			fmt.Fprint(stdout, repogov.LayoutSummary(lr))
		}
		if !repogov.LayoutPassed(lr) {
			code = 1
		}
	}
	return code
}

func runInit(root, configPath, agentFlag, platformFlag string, quiet, jsonOut, descriptive, seed bool, stdout, stderr io.Writer) int {
	return runInitWithLanguage(root, configPath, agentFlag, platformFlag, "", quiet, jsonOut, descriptive, seed, stdout, stderr)
}

// runInitWithLanguage is runInit with the -language flag value: a non-empty
// language must be a known tag and overrides the config's language for this
// run (it is written into a newly generated config and stated in every
// scaffolded agent file; an existing config is not modified -- use
// update-config -language for that).
func runInitWithLanguage(root, configPath, agentFlag, platformFlag, language string, quiet, jsonOut, descriptive, seed bool, stdout, stderr io.Writer) int {
	if agentFlag == "" && platformFlag == "" {
		fmt.Fprintln(stderr, "error: -agent or -platform is required for init")
		fmt.Fprintln(stderr, "usage: repogov -agent <name[,name…]> init")
		fmt.Fprintln(stderr, "       repogov -platform <name[,name…]> init")
		return 2
	}
	if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
		return code
	}
	langTag := ""
	if language != "" {
		tag, ok := repogov.NormalizeLanguage(language)
		if !ok {
			fmt.Fprintln(stderr, unknownLanguageMessage(language))
			return 2
		}
		langTag = tag
	}

	// Load config so that init_always_create (and any future init options) are
	// honored. Config is optional; missing files silently use defaults.
	cfgPath := configPath
	if cfgPath == "" {
		if found := repogov.FindConfig(root); found != "" {
			cfgPath = found
		}
	} else if !isAbsolute(cfgPath) {
		cfgPath = filepath.Join(root, cfgPath)
	}
	cfg, err := repogov.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config: %v\n", err)
		return 2
	}
	if descriptive {
		cfg.DescriptiveNames = true
	}
	if seed {
		cfg.InitAlwaysCreate = true
	}
	if langTag != "" {
		cfg.Language = langTag
	}

	entries, code := collectSchemas(root, agentFlag, platformFlag, stderr)
	if code != 0 {
		return code
	}

	// Determine if this is a multi-schema init.
	forAll := strings.EqualFold(agentFlag, "all") || strings.EqualFold(platformFlag, "all")

	if forAll || len(entries) > 1 {
		var schemas []repogov.LayoutSchema
		var platformNames []string
		for i := range entries {
			schemas = append(schemas, entries[i].schema)
			platformNames = append(platformNames, entries[i].name)
		}
		created, err := repogov.InitLayoutAllWithConfig(root, schemas, cfg)
		if err != nil {
			fmt.Fprintf(stderr, "error initializing layouts: %v\n", err)
			return 2
		}
		notice := initNotice(root)
		if notice != "" && !quiet {
			fmt.Fprintln(stderr, "note: "+notice)
		}
		displayName := strings.Join(platformNames, "+")
		if forAll {
			displayName = "all"
		}
		if !quiet && !jsonOut && len(created) > 0 {
			fmt.Fprintf(stdout, "Scaffolded %s layouts (%d items created):\n", displayName, len(created))
			for _, item := range created {
				fmt.Fprintf(stdout, "  + %s\n", item)
			}
		}
		if jsonOut {
			type initResult struct {
				Platform string   `json:"platform"`
				Created  []string `json:"created"`
				Notice   string   `json:"notice,omitempty"`
			}
			if created == nil {
				created = []string{}
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			enc.Encode([]initResult{{Platform: displayName, Created: created, Notice: notice}}) //nolint:errcheck
		}
		return 0
	}

	// Guard: collectSchemas may return an empty slice (e.g. -platform auto with no
	// detectable markers) without setting a non-zero exit code.
	if len(entries) == 0 {
		fmt.Fprintf(stderr, "error: no agent or platform could be resolved; specify -agent or -platform explicitly\n")
		return 2
	}

	// Single-schema path.
	schema := entries[0].schema
	name := entries[0].name

	created, err := repogov.InitLayoutWithConfig(root, schema, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error initializing layout: %v\n", err)
		return 2
	}
	notice := initNotice(root)
	if notice != "" && !quiet {
		fmt.Fprintln(stderr, "note: "+notice)
	}

	if jsonOut {
		out := struct {
			Platform string   `json:"platform"`
			Created  []string `json:"created"`
			Notice   string   `json:"notice,omitempty"`
		}{
			Platform: name,
			Created:  created,
			Notice:   notice,
		}
		if out.Created == nil {
			out.Created = []string{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out) //nolint:errcheck
		return 0
	}

	if len(created) == 0 {
		if !quiet {
			fmt.Fprintln(stdout, "Layout already exists -- nothing to create.")
		}
		return 0
	}

	if !quiet {
		fmt.Fprintf(stdout, "Scaffolded %s layout (%d items created):\n", name, len(created))
		for _, p := range created {
			fmt.Fprintf(stdout, "  + %s\n", p)
		}
	}
	return 0
}

func runValidate(root, configPath string, quiet, jsonOut bool, stdout, stderr io.Writer) int {
	if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
		return code
	}
	// Resolve config path the same way as runLimits.
	cfgPath := configPath
	if cfgPath == "" {
		if found := repogov.FindConfig(root); found != "" {
			cfgPath = found
		} else {
			if !quiet {
				fmt.Fprintln(stderr, "No config file found.")
				fmt.Fprintln(stderr, "Create repogov-config.json or use -config to specify a path.")
			}
			return 2
		}
	} else if !isAbsolute(cfgPath) {
		cfgPath = filepath.Join(root, cfgPath)
	}

	// Display path: slash-separated, relative to root when possible.
	displayPath := cfgPath
	if rel, err := filepath.Rel(root, cfgPath); err == nil {
		displayPath = filepath.ToSlash(rel)
	}

	cfg, err := repogov.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error loading config %s: %v\n", displayPath, err)
		return 2
	}

	violations := repogov.ValidateConfig(cfg)
	// The hints steer AI agents, so a changed block (outdated, or edited in
	// a pull request) is worth a look; it is a warning, never a failure.
	if modified, err := repogov.ConfigHintsModified(cfgPath); err == nil && modified {
		violations = append(violations, repogov.Violation{
			Field:    "_agent_hints",
			Severity: "warning",
			Message:  "differs from the block this repogov version writes (outdated, or edited); review the change, then run 'repogov update-config' to restore it",
		})
	}
	// Only errors fail, in every output mode; warnings never change the exit.
	exit := 0
	for _, v := range violations {
		if v.Severity == "error" {
			exit = 1
			break
		}
	}

	if jsonOut {
		if violations == nil {
			violations = []repogov.Violation{} // documented as [], never null
		}
		out := struct {
			Path       string              `json:"path"`
			Valid      bool                `json:"valid"`
			Violations []repogov.Violation `json:"violations"`
		}{
			Path:       displayPath,
			Valid:      exit == 0,
			Violations: violations,
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out) //nolint:errcheck
		return exit
	}

	if quiet {
		return exit
	}

	if len(violations) == 0 {
		fmt.Fprintf(stdout, "Config %s is valid.\n", displayPath)
		return 0
	}

	errors, warnings := 0, 0
	fmt.Fprintf(stdout, "Config %s has issues:\n\n", displayPath)
	for _, v := range violations {
		icon := "WARNING"
		if v.Severity == "error" {
			icon = "[FAIL]"
			errors++
		} else {
			warnings++
		}
		fmt.Fprintf(stdout, "  %s [%s] %s: %s\n", icon, v.Severity, v.Field, v.Message)
	}
	fmt.Fprintf(stdout, "\n%d error(s), %d warning(s)\n", errors, warnings)

	if errors > 0 {
		return 1
	}
	return 0
}

// findGitRoot walks up from dir searching for a directory that contains a
// ".git" entry (directory or file, to support Git worktrees). It returns the
// path to that directory, or "" when none is found before the filesystem root.
func findGitRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached filesystem root with no .git found.
			return ""
		}
		dir = parent
	}
}

// absRoot resolves root against the working directory without any git-root
// detection. It is used for an explicit -root, which is honored as given.
func absRoot(root string) string {
	if !isAbsolute(root) {
		if wd, err := os.Getwd(); err == nil {
			return filepath.Join(wd, root)
		}
	}
	return root
}

// resolveRoot returns the effective repository root when -root was NOT given
// explicitly: it resolves root (normally ".") to an absolute path and walks
// up to the nearest git repository root, so running from a subdirectory
// (e.g. .github/rules) targets the repository root rather than
// double-nesting scaffolded files. An explicit -root is never walked up (see
// absRoot).
//
// Falls back to the resolved absolute path when no .git is found (covers temp
// directories in tests and non-git working trees).
func resolveRoot(root string) string {
	abs := absRoot(root)
	// Walk up to the nearest git root.
	if git := findGitRoot(abs); git != "" {
		return git
	}
	// No git root found: use the resolved path as-is.
	return abs
}

// isAbsolute returns true if the path looks absolute on any platform.
func isAbsolute(path string) bool {
	if len(path) == 0 {
		return false
	}
	if path[0] == '/' || path[0] == '\\' {
		return true
	}
	// Windows drive letter: C:\...
	if len(path) >= 3 && path[1] == ':' && (path[2] == '/' || path[2] == '\\') {
		return true
	}
	return false
}

// agentsMdResults returns the layout findings for the root AGENTS.md: the
// prose-language check (WARN when the language is not stated; existing
// repos are never re-scaffolded) and, when the file exists but init cannot
// refresh its Context section (no single ordered marker pair), an INFO that
// says why and how to opt in. INFO never fails the run.
func agentsMdResults(root, lang string) []repogov.LayoutResult {
	rs := repogov.CheckAgentsMdLanguage(root, lang)
	info, err := os.Lstat(filepath.Join(root, "AGENTS.md"))
	if err != nil || !info.Mode().IsRegular() {
		return rs // absent, or reported as SKIP by the language check
	}
	if ok, reason := repogov.AgentsMdContextStatus(root); !ok {
		rs = append(rs, repogov.LayoutResult{Path: "AGENTS.md", Status: repogov.Info, Message: reason})
	}
	return rs
}

// initNotice returns the note init prints when the existing AGENTS.md at
// root was left unchanged because it lacks one ordered pair of Context
// markers (init itself succeeds; see [repogov.AgentsMdContextStatus]), or
// "" when its Context section is refreshable.
func initNotice(root string) string {
	if ok, reason := repogov.AgentsMdContextStatus(root); !ok {
		return reason
	}
	return ""
}

// unknownLanguageMessage explains why a -language value was refused and how
// to find a supported tag.
func unknownLanguageMessage(language string) string {
	return fmt.Sprintf("error: unknown -language %q; use a BCP 47 tag such as en-US, en-GB, es-419, pt-BR or zh-Hans (the full list is in the README language table)", language)
}

// runUpdateConfig adds or refreshes the "_agent_hints" block in the active
// JSON or YAML config, leaving every other byte of the file untouched. With
// a non-empty language it also sets the top-level language key (added when
// absent, replaced when present); without one an absent key is added as the
// default, en-US, and an existing value is never touched.
func runUpdateConfig(root, configPath, language string, quiet bool, stdout, stderr io.Writer) int {
	if code := checkExplicitConfig(root, configPath, stderr); code != 0 {
		return code
	}
	if language != "" {
		if _, ok := repogov.NormalizeLanguage(language); !ok {
			fmt.Fprintln(stderr, unknownLanguageMessage(language))
			return 2
		}
	}
	cfgPath := configPath
	if cfgPath == "" {
		cfgPath = repogov.FindConfig(root)
		if cfgPath == "" {
			fmt.Fprintln(stderr, "No config file found. Run 'repogov init' to create one.")
			return 2
		}
		// A discovered config sits at the root or in .github/. Never write
		// through a symlinked .github: the update would land outside the repo.
		if dir := filepath.Dir(cfgPath); filepath.Clean(dir) != filepath.Clean(root) {
			if info, err := os.Lstat(dir); err == nil && (info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !info.IsDir()) {
				fmt.Fprintf(stderr, "error updating %s: %s is a symlink or not a plain directory; not written -- replace it with a real directory\n",
					filepath.ToSlash(filepath.Base(dir)+"/"+filepath.Base(cfgPath)), filepath.Base(dir))
				return 2
			}
		}
	} else if !isAbsolute(cfgPath) {
		cfgPath = filepath.Join(root, cfgPath)
	}
	displayPath := cfgPath
	if rel, err := filepath.Rel(root, cfgPath); err == nil {
		displayPath = filepath.ToSlash(rel)
	}
	changed, err := repogov.UpgradeConfigWithLanguage(cfgPath, language)
	if err != nil {
		fmt.Fprintf(stderr, "error updating %s: %v\n", displayPath, err)
		return 2
	}
	if !quiet {
		what := "the current _agent_hints and a language key"
		if language != "" {
			tag, _ := repogov.NormalizeLanguage(language)
			what = "the current _agent_hints and language " + tag
		}
		if changed {
			fmt.Fprintf(stdout, "Updated %s with %s.\n", displayPath, what)
		} else {
			fmt.Fprintf(stdout, "%s already has %s.\n", displayPath, what)
		}
	}
	return 0
}

// wantPitfalls reports whether the agent-pitfall checks apply to a layout
// run: always for "all", otherwise when an agent with a pitfall check
// (cursor, gemini/antigravity) was requested.
func wantPitfalls(agentFlag string, isAll bool) bool {
	if isAll {
		return true
	}
	for _, a := range strings.Split(agentFlag, ",") {
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "cursor", "gemini":
			return true
		}
	}
	return false
}
