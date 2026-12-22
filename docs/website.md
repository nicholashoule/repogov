# Website

[site/](../site/) is published at <https://nicholashoule.github.io/repogov/>. It is
hand-written HTML with no build step.

## Updating

Change `site/`, run `make site` to check it, and open a pull request.
[pages.yml](../.github/workflows/pages.yml) runs the same check there and publishes the
site when the change reaches `main`. No release is needed. To publish again without a
change, run `gh workflow run pages.yml`.

- The site is live as soon as it merges, so describe only what is in the latest release,
  or say which version a feature starts with. Commands use `@latest`, so a release does
  not make them out of date.
- A new agent preset needs a row in the site's agent table; a test fails without one.
- `site/images/social-card.png` is the link preview, rendered from
  [social-card.html](../tools/site/social-card.html). The command is at the top of that
  file.

## Setup

Publishing needs one repository setting, made once: in Settings > Pages, set Source to
"GitHub Actions". Until then the workflow fails with a message saying so.
