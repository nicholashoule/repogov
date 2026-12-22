# Copilot Instructions

This file provides repository-level context to GitHub Copilot and compatible AI coding agents.

Prose language: American English (en-US). Write documentation (.md, .txt), code comments and commit messages in American English, with its spelling and conventions (American spelling: color, behavior, -ize); keep identifiers, code and quoted text as they are.

## Context
- Project overview: [README.md](../README.md)
- Extended documentation: [docs/](../docs/)
- Scoped rule files: [.github/rules/](rules/)
- Use the `*.md` naming convention and set `applyTo` in the YAML frontmatter (e.g. `applyTo: "**/*.go"`) to scope each file.

## File Constraints

**`.github` File Limit**: All files in `.github/` must not exceed the configured line limit (see `repogov-config.json`). Use `docs/` for detailed explanations.

**Handling the line limit (priority order):**
1. **Refactor First** - Remove redundancy, condense verbose explanations
2. **Move to `docs/`** - Relocate detailed content to `docs/` directory
3. **Link, Don't Repeat** - Reference external docs instead of duplicating
4. **Split Only When Necessary** - Only when content is a distinct concern; use cohesive files, descriptive names, and cross-references
5. **Governance** - Keep files within configured line limits (see repogov-config.json)

## Repository Commands

Run checks: `go run github.com/nicholashoule/repogov/cmd/repogov@latest -agent copilot`
Re-scaffold missing files: `go run github.com/nicholashoule/repogov/cmd/repogov@latest -agent copilot init`
