package repogov

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// utf8BOM is the UTF-8 byte order mark some editors prepend to text files.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// configNames lists supported config filenames in search order.
// JSON is preferred over YAML.
var configNames = []string{
	"repogov-config.json",
	"repogov-config.yaml",
	"repogov-config.yml",
}

// LoadConfig reads a configuration file from path and returns a [Config].
// JSON and YAML formats are supported, detected by file extension
// (.yaml/.yml for YAML, everything else as JSON). Missing fields are
// filled from [DefaultConfig], and the built-in limits are layered under the
// user's: the user's files, the user's rules, the built-in files, the
// built-in rules, then default (see [Config.Rules]). If the file does not
// exist, [DefaultConfig]
// is returned with a nil error, making configuration optional for callers.
// A symlink or special file is refused without being read, as is a file
// over 4 MiB: the config may come from an untrusted pull request, and a
// parse error quotes the offending line, so a config linked to a secrets
// file would print that secret to the CI log.
func LoadConfig(path string) (Config, error) {
	def := DefaultConfig()

	data, err := readConfigFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return def, nil
		}
		return Config{}, err
	}
	// Windows editors and PowerShell often save a UTF-8 BOM, which
	// encoding/json rejects; tolerate it.
	data = bytes.TrimPrefix(data, utf8BOM)

	var cfg Config
	if isYAML(path) {
		if err := unmarshalYAML(data, &cfg); err != nil {
			return Config{}, err
		}
	} else {
		if err := decodeConfigJSON(data, &cfg); err != nil {
			return Config{}, err
		}
	}
	// Canonicalize a known prose language tag ("en" -> "en-US"); an unknown
	// tag is kept verbatim so ValidateConfig can report it, and a missing or
	// empty one is the default (en-US).
	cfg.Language = effectiveLanguage(cfg.Language)

	// Merge missing fields from defaults.
	if cfg.Default == 0 {
		cfg.Default = def.Default
	}
	if cfg.WarningThreshold == 0 {
		cfg.WarningThreshold = def.WarningThreshold
	}
	if cfg.SkipDirs == nil {
		cfg.SkipDirs = def.SkipDirs
	}
	if cfg.IncludeExts == nil {
		cfg.IncludeExts = def.IncludeExts
	}
	// The built-in limits are a layer under the user's, never a replacement.
	// ResolveLimit consults, first match wins: the user's files, the user's
	// rules, the built-in files, the built-in rules, then default. So an
	// agent's built-in rules still govern its own directory when the config
	// lists rules only for another agent, and nothing has to be written to
	// the config to add an agent. An omitted list means the built-ins only;
	// an explicit empty list ([]) opts out of the built-in rules entirely.
	userRules := cfg.Rules
	switch {
	case cfg.Rules == nil:
		cfg.Rules = def.Rules
	case len(cfg.Rules) > 0:
		cfg.Rules = appendMissingRules(cfg.Rules, def.Rules)
	}
	switch {
	case cfg.MaxBytes == nil:
		cfg.MaxBytes = def.MaxBytes
	case len(cfg.MaxBytes) > 0:
		cfg.MaxBytes = appendMissingRules(cfg.MaxBytes, def.MaxBytes)
	}
	// Built-in file entries join the user's, unless the user already lists
	// the path or one of the user's rules matches it: a rule the user wrote
	// outranks a built-in per-file limit.
	if cfg.Files == nil {
		cfg.Files = make(map[string]int, len(def.Files))
	}
	for k, v := range def.Files {
		if _, ok := cfg.Files[k]; ok || anyRuleMatches(userRules, k) {
			continue
		}
		cfg.Files[k] = v
	}

	return cfg, nil
}

// appendMissingRules returns the user's rules followed by each built-in rule
// whose glob the user does not already list. The user's rules come first, so
// they win wherever both match (first match wins), and their indices -- which
// messages cite as rules[i] -- are unchanged.
func appendMissingRules(user, builtin []Rule) []Rule {
	have := make(map[string]bool, len(user))
	out := make([]Rule, 0, len(user)+len(builtin))
	for _, r := range user {
		have[r.Glob] = true
		out = append(out, r)
	}
	for _, r := range builtin {
		if !have[r.Glob] {
			out = append(out, r)
		}
	}
	return out
}

// anyRuleMatches reports whether any of rules matches path.
func anyRuleMatches(rules []Rule, path string) bool {
	for _, r := range rules {
		if ruleGlobMatches(r.Glob, path) {
			return true
		}
	}
	return false
}

// decodeConfigJSON decodes a JSON config into cfg strictly: an unknown
// top-level or nested key (e.g. a "warning_treshold" typo) is an error rather
// than a silent fall-back to defaults. Top-level keys starting with "_" are
// metadata (e.g. "_agent_hints") and are ignored, as is a top-level
// "$schema" key (an editor's JSON Schema reference).
func decodeConfigJSON(data []byte, cfg *Config) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k := range raw {
		if strings.HasPrefix(k, "_") || k == "$schema" {
			delete(raw, k)
		}
	}
	stripped, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(stripped))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return fmt.Errorf("%w; fix the key name (see the documented config keys) or prefix metadata keys with _", err)
	}
	return nil
}

// readConfigFile reads a config file that is a regular file of at most
// [maxConfigBytes] bytes; anything else is an error and is never opened.
func readConfigFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file (symlink or special file); not read", path)
	}
	if info.Size() > maxConfigBytes {
		return nil, fmt.Errorf("%s is %d bytes; refusing to read a config over %d bytes", path, info.Size(), maxConfigBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxConfigBytes { // grew after the Lstat
		return nil, fmt.Errorf("%s is over %d bytes; not read", path, maxConfigBytes)
	}
	return data, nil
}

// FindConfig searches for a repogov configuration file relative to root.
// It checks the repo root first, then .github/, returning the first file
// found. Within each location it tries filenames in order:
// repogov-config.json, repogov-config.yaml, repogov-config.yml.
// Returns an empty string if no config file exists.
//
// Precedence: repo root over .github/, JSON over YAML. Discovery uses
// os.Lstat, so a symlinked or dangling config is found and then refused by
// [LoadConfig] rather than silently skipped.
func FindConfig(root string) string {
	dirs := []string{
		root,
		filepath.Join(root, ".github"),
	}
	for _, dir := range dirs {
		for _, name := range configNames {
			p := filepath.Join(dir, name)
			if _, err := os.Lstat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// FindAllConfigs returns every config file present under root, ordered from
// highest to lowest precedence (matching the search order of [FindConfig]).
// The first entry, if any, is the active config. Subsequent entries are
// present but overridden.
func FindAllConfigs(root string) []string {
	dirs := []string{
		root,
		filepath.Join(root, ".github"),
	}
	var found []string
	for _, dir := range dirs {
		for _, name := range configNames {
			p := filepath.Join(dir, name)
			if _, err := os.Lstat(p); err == nil {
				found = append(found, p)
			}
		}
	}
	return found
}

// SaveConfig writes cfg to the given path. The format is determined by
// file extension: .yaml/.yml produces YAML, everything else produces
// indented JSON. A new file is created with mode 0644; an existing file
// keeps its permission bits. The write is atomic (temporary file plus
// rename), and a path that is a symlink or special file is refused.
func SaveConfig(path string, cfg Config) error { //nolint:gocritic // hugeParam: stable public API
	perm := os.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file (symlink or special file); refusing to write -- replace it with a regular file", path)
		}
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	var data []byte
	var err error
	if isYAML(path) {
		data, err = marshalYAML(cfg)
	} else {
		data, err = json.MarshalIndent(cfg, "", "  ")
		if err == nil {
			data = append(data, '\n')
		}
	}
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, perm)
}

// Violation describes a single config validation issue.
type Violation struct {
	// Field is the config field name (e.g. "default", "rules[0].glob").
	Field string

	// Message is a human-readable description of the issue.
	Message string

	// Severity is "error" for invalid config or "warning" for suboptimal.
	Severity string
}

// ValidateConfig checks cfg for structural and semantic issues and
// returns any [Violation] entries found. An empty slice means the
// config is valid. This is intended for CLI feedback and CI pipelines.
func ValidateConfig(cfg Config) []Violation { //nolint:gocritic // hugeParam: stable public API
	var vs []Violation

	// default must be non-negative.
	if cfg.Default < 0 {
		vs = append(vs, Violation{
			Field:    "default",
			Message:  fmt.Sprintf("must be >= 0, got %d", cfg.Default),
			Severity: "error",
		})
	}

	// warning_threshold must be 0-100.
	if cfg.WarningThreshold < 0 || cfg.WarningThreshold > 100 {
		vs = append(vs, Violation{
			Field:    "warning_threshold",
			Message:  fmt.Sprintf("must be 0-100, got %d", cfg.WarningThreshold),
			Severity: "error",
		})
	}

	// language must be a known prose-language tag; an unknown one is only a
	// warning because it merely leaves agents without a language directive.
	if cfg.Language != "" {
		if _, ok := LookupLanguage(cfg.Language); !ok {
			msg := fmt.Sprintf("unknown prose language tag %q; scaffolded agent files will not state a language", cfg.Language)
			if near := closestLanguages(cfg.Language); len(near) > 0 {
				msg += "; closest known tags: " + strings.Join(near, ", ")
			} else {
				msg += "; use a BCP 47 tag such as en-US, en-GB, es-419 or pt-BR (full list: repogov.KnownLanguages and the README language table)"
			}
			vs = append(vs, Violation{Field: "language", Message: msg, Severity: "warning"})
		}
	}

	// Rules validation.
	for i, r := range cfg.Rules {
		field := fmt.Sprintf("rules[%d]", i)
		if r.Glob == "" {
			vs = append(vs, Violation{
				Field:    field + ".glob",
				Message:  "glob pattern is empty",
				Severity: "error",
			})
		} else if _, err := filepath.Match(r.Glob, "test"); err != nil {
			vs = append(vs, Violation{
				Field:    field + ".glob",
				Message:  fmt.Sprintf("invalid glob pattern %q: %v", r.Glob, err),
				Severity: "error",
			})
		}
		if r.Limit != nil && *r.Limit < 0 {
			vs = append(vs, Violation{
				Field:    field + ".limit",
				Message:  fmt.Sprintf("must be >= 0, got %d", *r.Limit),
				Severity: "error",
			})
		}
	}

	// MaxBytes validation.
	for i, r := range cfg.MaxBytes {
		field := fmt.Sprintf("max_bytes[%d]", i)
		if r.Glob == "" {
			vs = append(vs, Violation{Field: field + ".glob", Message: "glob pattern is empty", Severity: "error"})
		} else if _, err := filepath.Match(r.Glob, "test"); err != nil {
			vs = append(vs, Violation{Field: field + ".glob", Message: fmt.Sprintf("invalid glob pattern %q: %v", r.Glob, err), Severity: "error"})
		}
		if r.Limit != nil && *r.Limit < 0 {
			vs = append(vs, Violation{Field: field + ".limit", Message: fmt.Sprintf("must be >= 0, got %d", *r.Limit), Severity: "error"})
		}
	}

	// Files validation, in sorted order: map order is random, and the report
	// must read the same on every run.
	filePaths := make([]string, 0, len(cfg.Files))
	for path := range cfg.Files {
		filePaths = append(filePaths, path)
	}
	sort.Strings(filePaths)
	for _, path := range filePaths {
		limit := cfg.Files[path]
		field := fmt.Sprintf("files[%q]", path)
		if path == "" {
			vs = append(vs, Violation{
				Field:    "files",
				Message:  "empty file path key",
				Severity: "error",
			})
		}
		if limit < 0 {
			vs = append(vs, Violation{
				Field:    field,
				Message:  fmt.Sprintf("must be >= 0, got %d", limit),
				Severity: "error",
			})
		}
		// Warn on backslashes (should use forward slashes).
		if strings.Contains(path, "\\") {
			vs = append(vs, Violation{
				Field:    field,
				Message:  "use forward slashes in file paths",
				Severity: "warning",
			})
		}
		// Each path segment must use safe characters (A-Z, a-z, 0-9, _, -, .).
		// Normalize backslashes first so Windows-style separators do not produce
		// a second violation on top of the backslash warning above.
		for _, seg := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
			if seg != "" && !isSafeFileSegment(seg) {
				vs = append(vs, Violation{
					Field:    field,
					Message:  fmt.Sprintf("path segment %q contains unsafe characters: only A-Z, a-z, 0-9, _, -, . are allowed", seg),
					Severity: "error",
				})
				break
			}
		}
	}

	// init_include_files / init_exclude_files must contain safe stem names.
	for i, entry := range cfg.InitIncludeFiles {
		if bare := templateStem(entry); !isSafeFileSegment(bare) {
			vs = append(vs, Violation{
				Field:    fmt.Sprintf("init_include_files[%d]", i),
				Message:  fmt.Sprintf("unsafe stem %q: only A-Z, a-z, 0-9, _, -, . are allowed", entry),
				Severity: "error",
			})
		}
	}
	for i, entry := range cfg.InitExcludeFiles {
		if bare := templateStem(entry); !isSafeFileSegment(bare) {
			vs = append(vs, Violation{
				Field:    fmt.Sprintf("init_exclude_files[%d]", i),
				Message:  fmt.Sprintf("unsafe stem %q: only A-Z, a-z, 0-9, _, -, . are allowed", entry),
				Severity: "error",
			})
		}
	}

	// Warn on duplicate glob patterns.
	seen := make(map[string]int)
	for i, r := range cfg.Rules {
		if prev, ok := seen[r.Glob]; ok {
			vs = append(vs, Violation{
				Field:    fmt.Sprintf("rules[%d].glob", i),
				Message:  fmt.Sprintf("duplicate glob %q (first at rules[%d])", r.Glob, prev),
				Severity: "warning",
			})
		}
		seen[r.Glob] = i
	}

	// Warn on files with a less-restrictive limit than a matching rule.
	// A stricter per-file limit (lower or zero/exempt) is fine, but a
	// higher limit may indicate a misconfiguration. Matching uses the same
	// implementation as [ResolveLimit] (ruleGlobMatches) so warnings agree
	// with resolution behavior, including trailing-slash directory globs.
	for _, path := range filePaths {
		limit := cfg.Files[path]
		for _, r := range cfg.Rules {
			if ruleGlobMatches(r.Glob, path) {
				if r.Limit != nil && *r.Limit > 0 && limit > *r.Limit {
					vs = append(vs, Violation{
						Field:    fmt.Sprintf("files[%q]", path),
						Message:  fmt.Sprintf("limit %d exceeds rule %q (limit %d); per-file entry takes precedence", limit, r.Glob, *r.Limit),
						Severity: "warning",
					})
				}
				break
			}
		}
	}

	return vs
}
