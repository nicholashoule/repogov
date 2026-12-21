# Git Hooks

`repogov` ships a cross-platform pre-commit hook implemented in Go. The hook
runs automatically before every commit and blocks the commit if any check fails.

## What the Hook Checks

The pre-commit hook (`scripts/hooks/pre-commit`) runs these steps in order.
All must pass for the commit to proceed.

### repogov governance

Runs `repogov -agent copilot` via `go run` to check line limits and layout. The
hook pins the latest published release (see the PIN POLICY comment at the pin), not
the code on the current branch; CI checks the branch's own code.

### demojify-sanitize

Runs `demojify` to detect emoji characters. If emoji are found, automatically
substitutes them, re-stages only the staged files the substitution changed, and
aborts so the user can review. Unstaged files and partially staged files are never
added; partially staged ones are listed for the user to stage by hand. File names
are handled NUL-delimited (`git diff -z`, `xargs -0`) and as literal pathspecs
(`git --literal-pathspecs`), so any name -- quotes, tabs, newlines, wildcards,
pathspec magic -- re-stages exactly that file.

### Go checks (pre-commit.go)

`scripts/hooks/pre-commit.go` runs these checks in order:

| Check | Tool | What it enforces |
|-------|------|------------------|
| `gofmt` | `gofmt -s` | Formatting of the staged Go files. Auto-fixes and re-stages fully staged files. |
| `go vet` | `go vet ./...` | Go static analysis. |
| `go test` | `go test ./...` | All tests must pass. |
| `golangci-lint config verify` | `golangci-lint config verify` | Validates `.golangci.yml` against the JSON schema. |
| `golangci-lint` | `golangci-lint run ./...` | Linter checks. Must be installed separately (v2+). |

### gofmt (auto-fix)

The formatting check covers only the staged `.go` files and **auto-fixes** instead
of just failing:

1. A file whose index matches the work tree is reformatted with `gofmt -s -w` and
   re-staged with `git add`; the commit proceeds.
2. A partially staged file is never touched or added: its staged content must
   already be formatted, or the check fails and asks you to format and stage it.
3. Untracked and unstaged files are never staged.

Every file name is passed after `--`, so a name that looks like a flag is never
read as one.

### Line limits

The governance step reads the limits from the repository's `repogov-config.json` (standard
discovery; see [cli.md](cli.md#config-file-discovery)). The built-in defaults are
listed in the [README](../README.md). Per-file overrides go in the `files` map:

```json
{
  "files": {
    "docs/design.md": 600,
    "CHANGELOG.md": 0
  }
}
```

A limit of `0` exempts the file from checking.

## Installation

Install once per clone using `make`:

```sh
make hooks
```

This copies `scripts/hooks/pre-commit` to `.git/hooks/pre-commit` and marks it
executable. The shell wrapper delegates to the Go implementation via `go run`,
so no compiled binary is required.

### Manual installation

```sh
cp scripts/hooks/pre-commit .git/hooks/pre-commit
chmod +x .git/hooks/pre-commit
```

### Uninstallation

```sh
rm .git/hooks/pre-commit
```

## How it works

The hook is made of these files:

| File | Purpose |
|------|---------|
| `scripts/hooks/pre-commit` | POSIX shell wrapper; runs repogov, demojify-sanitize, and delegates to pre-commit.go |
| `scripts/hooks/pre-commit.go` | Cross-platform Go implementation of gofmt, go vet, go test, and golangci-lint checks |

Because the implementation is `go run`-based, it works identically on Linux, macOS,
and Windows (via Git for Windows' bundled `sh.exe`) without any compiled artifacts to
commit or manage.

The shell wrapper changes to the repository root first, so `pre-commit.go` runs
there and takes no arguments.

## Output format

The governance step prints the `repogov` report (see [cli.md](cli.md)); demojify prints
`[PASS] no findings` or the files holding emoji. The Go checks print one line each:

```
[PASS] gofmt
[AUTO] gofmt: reformatted and re-staged the following files:
  repogov.go
[FAIL] gofmt: staged check.go is not formatted; it is partially staged, so run gofmt -s -w on it and stage it by hand
[PASS] go vet
[FAIL] go vet (run: make vet)
[PASS] go test
[FAIL] go test (run: make test)
[FAIL] golangci-lint config verify
[PASS] golangci-lint
[FAIL] golangci-lint (run: make lint)
```

## Skipping the hook

To bypass the hook for a single commit (use sparingly):

```sh
git commit --no-verify -m "message"
```

## See Also

- [cli.md](cli.md) — full CLI reference for running the same checks manually
- [design.md](design.md) — architecture and design decisions
