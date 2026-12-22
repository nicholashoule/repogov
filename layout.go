package repogov

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// LayoutSchema defines the expected directory structure for a repository's
// platform directory (e.g., .github/ or .cursor/).
type LayoutSchema struct {
	// Root is the directory to validate, relative to the repo root
	// (e.g., ".github" or ".cursor").
	Root string

	// Required lists files that must exist within Root.
	// Paths are relative to Root using forward slashes.
	Required []string

	// Alternatives maps a Required file to other files (paths relative to
	// Root) that satisfy the requirement when the required file is absent.
	// Layout checks accept any one of them that is a regular file (never a
	// directory, symlink or special file); 'repogov init' still creates the
	// required file itself. Example: Gemini requires GEMINI.md; AGENTS.md
	// satisfies it only when .gemini/settings.json lists AGENTS.md in
	// context.fileName, because Gemini CLI does not read AGENTS.md by
	// default (Antigravity does).
	Alternatives map[string][]string

	// Optional lists known files that may or may not exist.
	// Their absence does not produce a warning or failure.
	Optional []string

	// Dirs defines expectations for subdirectories within Root.
	// Keys are directory names; values specify glob patterns and
	// minimum file counts.
	Dirs map[string]DirRule

	// Naming enforces filename conventions within Root.
	Naming NamingRule
}

// DirRule defines expectations for a subdirectory within [LayoutSchema.Root].
type DirRule struct {
	// Glob is a filepath.Match pattern for valid filenames within the directory.
	Glob string `json:"glob"`

	// Min is the minimum required file count. Zero means no minimum.
	Min int `json:"min"`

	// Description is a human-readable purpose for the directory.
	Description string `json:"description"`

	// NoCreate prevents this directory from being created by 'repogov init'.
	// The directory is still recognized and checked by layout commands.
	NoCreate bool `json:"no_create,omitempty"`

	// Frontmatter lists YAML frontmatter keys that must be present in
	// every file within this directory. When non-empty, each file
	// matching Glob is checked for a YAML frontmatter block (delimited
	// by "---") containing the listed keys. For example,
	// Frontmatter: []string{"applyTo"} enforces that every
	// .instructions.md file declares an applyTo scope.
	Frontmatter []string `json:"frontmatter,omitempty"`
}

// NamingRule enforces filename conventions within a [LayoutSchema].
type NamingRule struct {
	// Case is the enforced case rule: "lowercase", "uppercase", or "any".
	// Empty string defaults to "any".
	//
	// When Case is "lowercase", files are expected to use kebab-case or
	// snake_case for multi-word names (e.g., developer-guide.md). Paths
	// listed in Exceptions are exempt from this rule.
	Case string `json:"case"`

	// Exceptions lists paths (relative to Root) exempt from the case rule.
	// These are typically platform-mandated names like ISSUE_TEMPLATE or
	// PULL_REQUEST_TEMPLATE.md, or convention patterns like *_AUDIT.md.
	Exceptions []string `json:"exceptions"`
}

// LayoutResult holds the outcome of a layout check for a single item.
type LayoutResult struct {
	// Path is the repo-relative path using forward slashes.
	Path string

	// Status is the check outcome: Pass, Warn, Fail, or Info; Skip for a
	// file that is not opened (a symlink or special file).
	Status Status

	// Message is a human-readable explanation of the result.
	Message string
}

// CheckLayout validates a repository's directory structure against a
// [LayoutSchema] and returns results for every required, optional, and
// unexpected file found. The root parameter is the path to the repo root
// (the parent of schema.Root).
func CheckLayout(root string, schema LayoutSchema) ([]LayoutResult, error) { //nolint:gocritic // hugeParam: LayoutSchema is part of the public API; changing to pointer would be a breaking change
	return CheckLayoutContext(context.Background(), root, schema)
}

// CheckLayoutContext is like [CheckLayout] but accepts a [context.Context]
// for cancellation support.
func CheckLayoutContext(ctx context.Context, root string, schema LayoutSchema) ([]LayoutResult, error) { //nolint:gocritic // hugeParam: LayoutSchema is part of the public API; changing to pointer would be a breaking change
	var results []LayoutResult

	layoutDir := filepath.Join(root, filepath.FromSlash(schema.Root))

	// Check if the root layout directory exists.
	if _, err := os.Stat(layoutDir); os.IsNotExist(err) {
		results = append(results, LayoutResult{
			Path:    schema.Root,
			Status:  Fail,
			Message: "directory does not exist: " + schema.Root + " -- FIX: run 'repogov init' to scaffold the structure",
		})
		return results, nil
	} else if err != nil {
		return nil, err
	}

	// File-only schemas (Root == "." with no subdirs) only validate specific
	// required/optional files. Walking the repo root would report all other
	// platform directories as unexpected, so we short-circuit here.
	if schema.Root == "." && len(schema.Dirs) == 0 {
		for _, req := range schema.Required {
			filePath := filepath.Join(root, filepath.FromSlash(req))
			// A directory of that name is not the file the agent reads.
			if info, err := os.Stat(filePath); err != nil || info.IsDir() {
				alt, why := presentAlternative(root, "", req, schema.Alternatives[req])
				if err == nil && why == "" {
					why = " (a directory has that name)"
				}
				if alt != "" {
					results = append(results, LayoutResult{
						Path:    req,
						Status:  Pass,
						Message: "required file absent but satisfied by " + alt,
					})
					continue
				}
				results = append(results, LayoutResult{
					Path:    req,
					Status:  Fail,
					Message: "missing required file" + why + " -- FIX: create " + req + " or run 'repogov init'",
				})
			} else {
				results = append(results, LayoutResult{
					Path:    req,
					Status:  Pass,
					Message: "required file present",
				})
			}
		}
		for _, opt := range schema.Optional {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(opt))); err == nil {
				results = append(results, LayoutResult{
					Path:    opt,
					Status:  Info,
					Message: "optional file present",
				})
			}
		}
		return results, nil
	}

	// Build exception set for naming checks.
	exceptionSet := make(map[string]bool, len(schema.Naming.Exceptions))
	for _, e := range schema.Naming.Exceptions {
		exceptionSet[e] = true
	}

	// Track which required files are found.
	requiredFound := make(map[string]bool, len(schema.Required))
	for _, r := range schema.Required {
		requiredFound[r] = false
	}

	// Build optional set for quick lookup.
	optionalSet := make(map[string]bool, len(schema.Optional))
	for _, o := range schema.Optional {
		optionalSet[o] = true
	}

	// Track files found per managed directory.
	dirFileCounts := make(map[string]int)

	// Collect all files under the layout directory.
	var allFiles []string
	walk := layoutDir
	if schema.Root == "." {
		walk = walkRoot(layoutDir)
	}
	err := filepath.WalkDir(walk, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		// Never walk git internals regardless of schema, whether .git is a
		// directory or a file (e.g., worktree gitdir pointer).
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		relPath, err := filepath.Rel(layoutDir, path)
		if err != nil {
			relPath = path
		}
		relPath = filepath.ToSlash(relPath)
		allFiles = append(allFiles, relPath)
		return nil
	})
	if err != nil {
		return results, err
	}

	// Classify each file.
	for _, relPath := range allFiles {
		// relPath and schema.Dirs keys use forward slashes on every platform,
		// so split with path, not filepath.
		dir := path.Dir(relPath)
		if dir == "." {
			dir = ""
		}
		// dirKey is the schema.Dirs lookup key: ".", for files sitting directly
		// under schema.Root (dir == ""), or the subdirectory name otherwise.
		dirKey := dir
		if dirKey == "" {
			dirKey = "."
		}
		name := path.Base(relPath)

		// Silently skip .gitkeep and README.md files in managed directories;
		// they are infrastructure created by 'repogov init' and should not
		// trigger unexpected-file, frontmatter, or naming warnings.
		if name == ".gitkeep" || name == "README.md" {
			continue
		}

		// Whether the file matches a managed directory's glob. Also counts
		// toward that directory's minimum regardless of required/optional
		// status.
		inManagedDir := false
		// managedElsewhere: under a NoCreate directory with no glob, whose
		// contents this schema recognizes but does not enforce.
		managedElsewhere := false
		if rule, ok := schema.Dirs[dirKey]; ok {
			managedElsewhere = rule.NoCreate && rule.Glob == ""
			if rule.Glob == "" || matchGlob(rule.Glob, name) {
				inManagedDir = true
				dirFileCounts[dirKey]++
			}
		}

		// A NoCreate directory with no glob is "managed elsewhere" (e.g. .claude,
		// .github/workflows, .opencode): its whole subtree is accepted, not just
		// files directly inside it. Without this, ".claude/rules/a.md" was
		// reported as an unexpected file under the root layout.
		if !inManagedDir {
			for p := path.Dir(dir); p != "." && p != "/" && p != ""; p = path.Dir(p) {
				if rule, ok := schema.Dirs[p]; ok && rule.NoCreate && rule.Glob == "" {
					inManagedDir = true
					managedElsewhere = true
					break
				}
			}
		}

		// checkManagedFrontmatter validates frontmatter for files in managed
		// directories with a Frontmatter requirement. It runs for every
		// matching file -- including files that are also listed in Required
		// or Optional -- so listing a file explicitly never exempts it from
		// the directory's frontmatter contract.
		checkManagedFrontmatter := func() {
			if rule, ok := schema.Dirs[dirKey]; ok && len(rule.Frontmatter) > 0 && inManagedDir {
				absPath := filepath.Join(layoutDir, filepath.FromSlash(relPath))
				results = append(results, checkFrontmatter(absPath, filepath.ToSlash(filepath.Join(schema.Root, relPath)), rule.Frontmatter)...)
			}
		}

		// Check required.
		if _, isRequired := requiredFound[relPath]; isRequired {
			requiredFound[relPath] = true
			results = append(results, LayoutResult{
				Path:    filepath.ToSlash(filepath.Join(schema.Root, relPath)),
				Status:  Pass,
				Message: "required file present",
			})
			checkManagedFrontmatter()
			continue
		}

		// Check optional.
		if optionalSet[relPath] {
			results = append(results, LayoutResult{
				Path:    filepath.ToSlash(filepath.Join(schema.Root, relPath)),
				Status:  Info,
				Message: "optional file present",
			})
			checkManagedFrontmatter()
			continue
		}

		if !inManagedDir {
			results = append(results, LayoutResult{
				Path:    filepath.ToSlash(filepath.Join(schema.Root, relPath)),
				Status:  Warn,
				Message: "unexpected file -- not in required, optional, or managed dirs",
			})
		}

		// Check YAML frontmatter requirements for managed directories.
		checkManagedFrontmatter()

		// Check naming conventions, except where contents are not enforced:
		// the root preset must not fail docs/ADR.md, nor a file in a project
		// directory it does not know (already reported as unexpected).
		notEnforced := managedElsewhere || (schema.Root == "." && dir != "" && !inManagedDir)
		if !notEnforced && schema.Naming.Case != "" && schema.Naming.Case != "any" {
			if !exceptionSet[relPath] && !exceptionSet[dir] && !exceptionSet[name] {
				if violation := checkNaming(name, schema.Naming.Case); violation != "" {
					results = append(results, LayoutResult{
						Path:    filepath.ToSlash(filepath.Join(schema.Root, relPath)),
						Status:  Fail,
						Message: violation + " -- FIX: rename to " + fixedCaseName(name, schema.Naming.Case),
					})
				}
			}
		}
	}

	// Report missing required files.
	for _, r := range schema.Required {
		if !requiredFound[r] {
			alt, why := presentAlternative(root, schema.Root, r, schema.Alternatives[r])
			if alt != "" {
				results = append(results, LayoutResult{
					Path:    filepath.ToSlash(filepath.Join(schema.Root, r)),
					Status:  Pass,
					Message: "required file absent but satisfied by " + alt,
				})
				continue
			}
			results = append(results, LayoutResult{
				Path:    filepath.ToSlash(filepath.Join(schema.Root, r)),
				Status:  Fail,
				Message: "missing required file" + why + " -- FIX: create " + filepath.ToSlash(filepath.Join(schema.Root, r)) + " or run 'repogov init'",
			})
		}
	}

	// Check subdirectory minimum counts.
	for _, dirName := range sortedDirNames(schema.Dirs) {
		rule := schema.Dirs[dirName]
		if rule.Min > 0 {
			count := dirFileCounts[dirName]
			status := Pass
			if count < rule.Min {
				status = Fail
			}
			results = append(results, LayoutResult{
				Path:    filepath.ToSlash(filepath.Join(schema.Root, dirName)),
				Status:  status,
				Message: formatDirCountMessage(dirName, rule, count),
			})
		}
	}

	return results, nil
}

// presentAlternative returns the first file in alts that is a regular file
// under root/base, or "" when none is. A directory, symlink or special file
// with an alternative's name is not an instruction file the agent reads, so
// it never satisfies the requirement. A pairing listed in
// [conditionalAlternatives] counts only when its condition holds; when it
// does not, why explains the rejection (for the missing-file message).
func presentAlternative(root, base, required string, alts []string) (alt, why string) {
	for _, a := range alts {
		info, err := os.Lstat(filepath.Join(root, base, filepath.FromSlash(a)))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		key := [2]string{path.Join(filepath.ToSlash(base), required), path.Join(filepath.ToSlash(base), a)}
		if cond := conditionalAlternatives[key]; cond != nil {
			if reason := cond(root); reason != "" {
				if why == "" {
					why = " (" + a + " is present, but " + reason + ")"
				}
				continue
			}
		}
		return a, ""
	}
	return "", why
}

// matchGlob wraps filepath.Match against a bare filename (no path
// separators), discarding the pattern-syntax error: patterns come from
// [DirRule.Glob] values that [ValidateConfig] vets separately.
func matchGlob(pattern, name string) bool {
	ok, _ := filepath.Match(pattern, name)
	return ok
}

// checkNaming returns a violation message if name does not conform to
// the given case rule ("lowercase" or "uppercase"). Returns empty string
// if the name conforms.
func checkNaming(name string, caseRule string) string {
	switch caseRule {
	case "lowercase":
		if name != strings.ToLower(name) {
			return "naming violation: expected lowercase"
		}
	case "uppercase":
		if name != strings.ToUpper(name) {
			return "naming violation: expected uppercase"
		}
	}
	return ""
}

// fixedCaseName returns name converted to the case the rule expects, for
// use in FIX hints. An uppercase rule suggests the uppercase form; any
// other rule suggests lowercase.
func fixedCaseName(name, caseRule string) string {
	if caseRule == "uppercase" {
		return strings.ToUpper(name)
	}
	return strings.ToLower(name)
}

// formatDirCountMessage returns the per-directory summary line used for both
// the minimum-met (PASS) and minimum-not-met (FAIL) outcomes; the status
// itself conveys which case applies.
func formatDirCountMessage(dir string, rule DirRule, count int) string {
	desc := rule.Description
	if desc == "" {
		desc = dir
	}
	return strings.Join([]string{
		desc, " -- ",
		intStr(count), " file(s) matching ", rule.Glob,
		" (min: ", intStr(rule.Min), ")",
	}, "")
}

// StripFrontmatter returns a copy of schema with all [DirRule.Frontmatter]
// slices cleared. Use this to disable frontmatter validation when
// [Config.SkipFrontmatter] is true.
func StripFrontmatter(schema LayoutSchema) LayoutSchema { //nolint:gocritic // hugeParam: LayoutSchema is part of the public API
	if len(schema.Dirs) == 0 {
		return schema
	}
	dirs := make(map[string]DirRule, len(schema.Dirs))
	for k, v := range schema.Dirs {
		v.Frontmatter = nil
		dirs[k] = v
	}
	schema.Dirs = dirs
	return schema
}

// checkFrontmatter validates that the file at absPath contains a YAML
// frontmatter block (delimited by "---") with all requiredKeys present.
// It returns zero or more LayoutResult entries (PASS for valid, FAIL for
// missing delimiter or missing keys, SKIP for a symlink or special file).
// displayPath is used in results.
func checkFrontmatter(absPath, displayPath string, requiredKeys []string) []LayoutResult {
	if len(requiredKeys) == 0 {
		return nil
	}

	// Only regular files are opened: a symlink could expose a file outside
	// the repo and a FIFO or device would block the check indefinitely. Such
	// a file is reported as Skip, never followed, consistent with the line
	// limit check ([CheckDir]).
	info, err := os.Lstat(absPath)
	if err != nil {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Fail,
			Message: fmt.Sprintf("frontmatter: unable to read file: %v", err),
		}}
	}
	if !info.Mode().IsRegular() {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Skip,
			Message: "frontmatter not checked: not a regular file (symlink or special file); not followed",
		}}
	}

	f, err := os.Open(absPath)
	if err != nil {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Fail,
			Message: fmt.Sprintf("frontmatter: unable to read file: %v", err),
		}}
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), pitfallMaxFileBytes)
	readError := func(err error) []LayoutResult {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Fail,
			Message: fmt.Sprintf("frontmatter: error reading file: %v", err),
		}}
	}

	// First line must be "---" (after a UTF-8 BOM, which Windows editors
	// often prepend).
	first := scanner.Scan()
	if err := scanner.Err(); err != nil {
		return readError(err)
	}
	if !first || strings.TrimSpace(strings.TrimPrefix(scanner.Text(), string(utf8BOM))) != "---" {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Fail,
			Message: "missing YAML frontmatter delimiter '---' on first line -- FIX: add YAML frontmatter block",
		}}
	}

	// Collect keys from the frontmatter block until the closing "---".
	foundKeys := make(map[string]bool)
	closed := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "---" {
			closed = true
			break
		}
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue // nested or blank: only top-level keys count
		}
		if k, _, ok := yamlSplitKV(strings.TrimSpace(yamlStripComment(line))); ok {
			foundKeys[yamlUnquote(k)] = true // "applyTo": is the key applyTo
		}
	}
	// Before the closing check: a read that stopped early is not an unclosed
	// block, and must be reported with its cause.
	if err := scanner.Err(); err != nil {
		return readError(err)
	}

	if !closed {
		return []LayoutResult{{
			Path:    displayPath,
			Status:  Fail,
			Message: "YAML frontmatter block not closed -- FIX: add closing '---' delimiter",
		}}
	}

	var results []LayoutResult
	for _, key := range requiredKeys {
		if foundKeys[key] {
			results = append(results, LayoutResult{
				Path:    displayPath,
				Status:  Pass,
				Message: fmt.Sprintf("frontmatter key %q present", key),
			})
		} else {
			results = append(results, LayoutResult{
				Path:    displayPath,
				Status:  Fail,
				Message: fmt.Sprintf("missing required frontmatter key %q -- FIX: add '%s' to YAML frontmatter", key, key),
			})
		}
	}
	return results
}
