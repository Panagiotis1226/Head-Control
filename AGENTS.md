# Instructions for coding agents

These rules apply to every commit pushed to this repository and every pull
request opened against it, on any branch.

- **No `Co-Authored-By` or tool-attribution trailers in the PR description,
  and none in commits either.** Contributors own their contributions. Whatever
  tooling produced the diff, the person opening the PR is its author: they have
  read every line, they can explain why it works, they can answer review
  questions without going back to a model, and they are accountable for the
  consequences of merging it. Do not add a trailer, footer, or description line
  that spreads that ownership onto a tool. This includes session links and
  "generated with" lines.

- **Keep the PR description short.** Under 1000 words, and usually far less —
  a few paragraphs. Reviewers read the diff; the description exists to explain
  what the diff cannot say for itself. This is well below what an agent will
  produce by default, so cut before you post.

## Workflow

- Work on `dev`. `main` is the release branch: a merge to `main` that adds a new
  version heading to `CHANGELOG.md` publishes that version (see
  `.github/workflows/release.yaml`). Never push to `main` directly.
- Every push to `dev` builds `ghcr.io/panagiotis1226/head-control:dev`.
- GitHub Actions are pinned to a full commit with the release as a comment:
  `uses: owner/action@<40-character commit> # vX.Y.Z`. Keep that form when adding or
  updating an action; never use a bare tag such as `@v4`. Dependabot updates the pins.
- A release needs a `## [x.y.z] — date` heading in `CHANGELOG.md`, with an
  "Upgrade notes" block first when users have to do something.
