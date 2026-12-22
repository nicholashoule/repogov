# Releasing

A release is a tag on `main`, `vX.Y.Z`, with a section in
[CHANGELOG.md](../CHANGELOG.md). Go uses the tag directly; pushing it also publishes
the GitHub release with that section as its notes.

## Preparing

In a pull request:

1. Rename `## [Unreleased]` in `CHANGELOG.md` to `## [vX.Y.Z]`, without a date, and
   start a new empty `Unreleased` above it. Open the section with what the release
   is about, and list under `Breaking` what an upgrade may notice.
2. Add the version to the links at the end of the file, and point `[Unreleased]`
   at it.

`go run ./tools/release vX.Y.Z` prints the notes. Leave the version pinned in
[scripts/hooks/pre-commit](../scripts/hooks/pre-commit) alone: it must name a
published release.

## Tagging

Once the pull request is merged and CI has passed on `main`:

```sh
git switch main && git pull --ff-only
git tag vX.Y.Z && git push origin vX.Y.Z
```

[release.yml](../.github/workflows/release.yml) then publishes the release. It
refuses a tag that is not on `main` or has no section in `CHANGELOG.md`, and marks
one with a pre-release part, such as `vX.Y.Z-rc.1`, as a pre-release.

## Afterward

Change the version pinned in `scripts/hooks/pre-commit` to the new release, in a
pull request of its own, and run `make hooks` to reinstall the hook.

## When Something Goes Wrong

- **The workflow failed.** Run it again with `gh run rerun <run-id>`. It also
  corrects the title and notes of a release made by hand.
- **The release has a problem.** Release a new patch version. Never move or reuse a
  tag: the Go module proxy keeps the first copy of a version for good.
