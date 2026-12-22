//go:build ignore

// pre-commit.go is the cross-platform implementation of the pre-commit Git
// hook. It is invoked by scripts/hooks/pre-commit via `go run` so the logic
// runs natively on Linux, macOS, and Windows without relying on POSIX
// shell utilities beyond the minimal shebang wrapper.
//
// Install once with:
//
//	make hooks
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func main() {
	if !checkFmt() || !checkVet() || !checkTest() || !checkLint() {
		os.Exit(1)
	}
}

// checkFmt checks the staged Go files only, mirroring the sh hook's
// restage_changed: a file whose index matches the work tree is reformatted
// with gofmt -s -w and re-staged; a partially staged file is never touched or
// added, and its staged content (from the index) must already be formatted.
// Untracked and unstaged files are never staged. Every name follows "--", so
// a file named like a flag ("-r=...", "-cpuprofile=x") is never an option.
func checkFmt() bool {
	out, err := exec.Command("git", "diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR", "--", "*.go").Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[FAIL] gofmt: listing staged files: %v\n", err)
		return false
	}
	var clean, partial []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" {
			continue
		}
		// git diff --quiet exits 0 when the index matches the work tree; any
		// other result counts as partially staged, so the file is never added.
		if exec.Command("git", "--literal-pathspecs", "diff", "--quiet", "--", f).Run() == nil {
			clean = append(clean, f)
		} else {
			partial = append(partial, f)
		}
	}

	ok := true
	for _, f := range partial {
		blob, err := exec.Command("git", "cat-file", "blob", ":"+f).Output()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[FAIL] gofmt: reading staged %s: %v\n", f, err)
			ok = false
			continue
		}
		chk := exec.Command("gofmt", "-s", "-l")
		chk.Stdin = strings.NewReader(string(blob))
		if res, err := chk.Output(); err != nil || len(strings.TrimSpace(string(res))) > 0 {
			fmt.Fprintf(os.Stderr, "[FAIL] gofmt: staged %s is not formatted; it is partially staged, so run gofmt -s -w on it and stage it by hand\n", f)
			ok = false
		}
	}

	var unformatted []string
	if len(clean) > 0 {
		out, err := exec.Command("gofmt", append([]string{"-s", "-l", "--"}, clean...)...).Output()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[FAIL] gofmt: %v\n", err)
			return false
		}
		for _, f := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f = strings.TrimSpace(f); f != "" {
				unformatted = append(unformatted, f)
			}
		}
	}
	if len(unformatted) == 0 {
		if ok {
			fmt.Fprintln(os.Stderr, "[PASS] gofmt")
		}
		return ok
	}

	fix := exec.Command("gofmt", append([]string{"-s", "-w", "--"}, unformatted...)...)
	fix.Stderr = os.Stderr
	if err := fix.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "[FAIL] gofmt -w: %v\n", err)
		return false
	}
	// --literal-pathspecs and "--" make each name match only itself: a name
	// holding pathspec magic (":(glob)**") or a wildcard, or starting with
	// "-", must never stage other files or be read as an option.
	fmt.Fprintln(os.Stderr, "[AUTO] gofmt: reformatted and re-staged the following files:")
	for _, f := range unformatted {
		if err := exec.Command("git", "--literal-pathspecs", "add", "--", f).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: could not re-stage %s: %v\n", f, err)
			continue
		}
		fmt.Fprintf(os.Stderr, "  %s\n", f)
	}
	return ok
}

// checkVet runs go vet ./... and reports any issues.
func checkVet() bool {
	cmd := exec.Command("go", "vet", "./...")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FAIL] go vet (run: make vet)")
		return false
	}
	fmt.Fprintln(os.Stderr, "[PASS] go vet")
	return true
}

// checkTest runs go test ./... and blocks the commit on failure.
func checkTest() bool {
	cmd := exec.Command("go", "test", "./...")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FAIL] go test (run: make test)")
		return false
	}
	fmt.Fprintln(os.Stderr, "[PASS] go test")
	return true
}

// checkLint runs golangci-lint config verify and golangci-lint run ./...,
// blocking the commit on failure.
// golangci-lint must be installed:
//
//	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
func checkLint() bool {
	path, err := exec.LookPath("golangci-lint")
	if err != nil {
		fmt.Fprintln(os.Stderr, "[FAIL] golangci-lint not found on PATH.")
		fmt.Fprintln(os.Stderr, "Install it with:")
		fmt.Fprintln(os.Stderr, "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest")
		return false
	}

	// Validate the config against the JSON schema before running.
	verify := exec.Command(path, "config", "verify")
	verify.Stdout = os.Stderr
	verify.Stderr = os.Stderr
	if err := verify.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FAIL] golangci-lint config verify")
		return false
	}

	cmd := exec.Command(path, "run", "./...")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "[FAIL] golangci-lint (run: make lint)")
		return false
	}
	fmt.Fprintln(os.Stderr, "[PASS] golangci-lint")
	return true
}
