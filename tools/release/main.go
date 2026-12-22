// Command release prints the GitHub release notes for a version: its section of
// CHANGELOG.md, with each paragraph and list item on one line and links to files
// pointed at the tag's copies. It fails when the version has no section, so a
// release cannot go out unexplained. It publishes nothing; the release workflow
// does (docs/release.md).
//
// Usage: go run ./tools/release TAG, from the root of the repository.
package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

const repository = "https://github.com/nicholashoule/repogov"

var (
	// fileLink matches the target of a link to a file in the repository: one
	// without a scheme that is not a heading of the same page. The first
	// alternative consumes inline code, whose text is not a link.
	fileLink = regexp.MustCompile("`[^`]*`|" + `\]\(([A-Za-z0-9_.][A-Za-z0-9_./-]*(?:#[^)]*)?)\)`)
	// bullet and number match a line that starts a list item.
	bullet = regexp.MustCompile(`^\s*[-*+]\s`)
	number = regexp.MustCompile(`^\s*([0-9]+)[.)]\s`)
	// reference matches a line of the link list at the end of the changelog.
	reference = regexp.MustCompile(`^\[([^]]+)\]:\s+(\S+)$`)
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: release TAG")
		os.Exit(2)
	}
	changelog, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
	text, err := notes(string(changelog), os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
	fmt.Print(text)
}

// startsItem reports whether line starts a list item after the line before it. As
// in Markdown, a number other than 1 does so only in a numbered list: a wrapped
// sentence can have "44." at the start of a line.
func startsItem(line, before string) bool {
	if bullet.MatchString(line) {
		return true
	}
	m := number.FindStringSubmatch(line)
	return len(m) == 2 && (m[1] == "1" || number.MatchString(before))
}

// notes returns the release notes for tag from the text of the changelog.
func notes(changelog, tag string) (string, error) {
	var lines []string
	compare := ""
	inSection, fenced := false, false
	for line := range strings.Lines(strings.ReplaceAll(changelog, "\r\n", "\n")) {
		line = strings.TrimRight(line, "\n")
		if m := reference.FindStringSubmatch(line); m != nil {
			if m[1] == tag {
				compare = m[2]
			}
			inSection = false
			continue
		}
		if strings.HasPrefix(line, "## ") {
			inSection = line == "## ["+tag+"]"
			continue
		}
		if !inSection {
			continue
		}
		trimmed := strings.TrimSpace(line)
		fence := strings.HasPrefix(trimmed, "```")
		// GitHub shows every newline in release notes as a line break, so the
		// rest of a wrapped paragraph joins the line before it.
		joins := !fenced && !fence && trimmed != "" && len(lines) > 0 && lines[len(lines)-1] != "" &&
			!strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "|") &&
			!strings.HasPrefix(lines[len(lines)-1], "#") && !startsItem(line, lines[len(lines)-1])
		if joins {
			lines[len(lines)-1] += " " + trimmed
		} else {
			lines = append(lines, line)
		}
		if fence {
			fenced = !fenced
		}
	}
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	if text == "" {
		return "", fmt.Errorf("CHANGELOG.md has no section for %s; add one before tagging (docs/release.md)", tag)
	}
	text = fileLink.ReplaceAllStringFunc(text, func(link string) string {
		target, isLink := strings.CutPrefix(link, "](")
		if !isLink {
			return link
		}
		return "](" + repository + "/blob/" + tag + "/" + target
	})
	if compare != "" {
		text += "\n\n**Full changelog:** " + compare
	}
	return text + "\n", nil
}
