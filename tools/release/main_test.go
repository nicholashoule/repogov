package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const sample = `# Changelog

## [Unreleased]

## [v1.5.0]

Minor: a sentence that
goes on.

### Added

- One item ([docs/cli.md](docs/cli.md#paths))
  in two lines (#1).
- Another, with [a site](https://example.com) and code: ` + "`@[label](path)`" + `.

` + "```sh\nfirst\nsecond\n```" + `

## [v1.4.0]

Older.

[v1.5.0]: https://example.com/compare/v1.4.0...v1.5.0
[v1.4.0]: https://example.com/compare/v1.3.0...v1.4.0
`

func TestNotes(t *testing.T) {
	want := "Minor: a sentence that goes on.\n\n### Added\n\n" +
		"- One item ([docs/cli.md](" + repository + "/blob/v1.5.0/docs/cli.md#paths)) in two lines (#1).\n" +
		"- Another, with [a site](https://example.com) and code: `@[label](path)`.\n\n" +
		"```sh\nfirst\nsecond\n```\n\n" +
		"**Full changelog:** https://example.com/compare/v1.4.0...v1.5.0\n"
	for name, text := range map[string]string{"LF": sample, "CRLF": strings.ReplaceAll(sample, "\n", "\r\n")} {
		got, err := notes(text, "v1.5.0")
		if err != nil || got != want {
			t.Errorf("%s: notes = %q, %v; want %q", name, got, err, want)
		}
	}
	if got, err := notes(sample, "v1.4.0"); err != nil || !strings.HasPrefix(got, "Older.\n") {
		t.Errorf("v1.4.0: notes = %q, %v", got, err)
	}
}

func TestNotesLists(t *testing.T) {
	got, err := notes("## [v1.0.0]\n\n- one allocation instead of\n  44. Text goes on.\n\nSteps:\n1. first\n   part\n2. second\n", "v1.0.0")
	want := "- one allocation instead of 44. Text goes on.\n\nSteps:\n1. first part\n2. second\n"
	if err != nil || got != want {
		t.Errorf("notes = %q, %v; want %q", got, err, want)
	}
}

func TestNotesRefusesMissingSection(t *testing.T) {
	for _, tag := range []string{"v1.6.0", "v1.5", "1.5.0", "vUnreleased"} {
		if got, err := notes(sample, tag); err == nil {
			t.Errorf("%s: notes = %q, want an error", tag, got)
		}
	}
}

// TestNotesForNewestVersion rehearses a release on every change: the newest
// version in the changelog has notes, and their links name existing files.
func TestNotesForNewestVersion(t *testing.T) {
	data, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	m := regexp.MustCompile(`(?m)^## \[(v[0-9][^]]*)\]`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatal("CHANGELOG.md has no version section")
	}
	text, err := notes(string(data), m[1])
	if err != nil {
		t.Fatal(err)
	}
	files := regexp.MustCompile(regexp.QuoteMeta(repository+"/blob/"+m[1]+"/")+`([^)#]+)`).FindAllStringSubmatch(text, -1)
	for _, file := range files {
		if _, err := os.Stat("../../" + file[1]); err != nil {
			t.Errorf("the notes link to a missing file: %v", err)
		}
	}
	if !strings.Contains(text, "**Full changelog:** "+repository+"/compare/") {
		t.Errorf("CHANGELOG.md has no compare link for %s", m[1])
	}
}
