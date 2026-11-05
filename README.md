# gh-pr-artifact

`gh-pr-artifact` is a standalone GitHub CLI extension for listing, creating, or replacing
named Markdown pull request artifacts, including native image and video
attachments.

For agent instructions, see the [gh-pr-artifact skill](.github/skills/gh-pr-artifact/SKILL.md).

## Usage

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The target may be a pull request number or URL. A URL selects its own host and
repository; otherwise `--repo`, `GH_REPO`, or the current checkout is used.
`--commit` defaults to the resolved pull request head OID.

## Listing artifacts

```sh
gh pr-artifact list 123 --repo OWNER/REPO
gh pr-artifact list https://github.com/OWNER/REPO/pull/123
```

Lists all artifacts, following pagination automatically. Terminal output shows
artifact numbers, names, and abbreviated commit OIDs. When piped or redirected,
output is headerless tab-separated rows of number, name, and full commit OID.
An empty list produces no rows when piped and "No artifacts found" in a terminal.

## Markdown attachments

Reference local files normally from the Markdown body:

```md
# Visual report

## Before

![Login form before the change](./screenshots/before.png)

## After

![Login form after the change](./screenshots/after.png)
```

Then explicitly upload each referenced file with `--attach`:

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The extension replaces matching local Markdown destinations with their
uploaded GitHub user-attachment URLs. Relative destinations are resolved
against the `--body-file` directory first, then the current directory. An
attached file that is not referenced in the body is appended to the artifact.

Repeat `--attach` for up to 50 files. To set alt text for an image that is
appended rather than already referenced, add it after `#` and quote the
argument:

```sh
--attach './screenshots/after.png#Login form after the change'
```

Images may be PNG, JPG, JPEG, GIF, WebP, or SVG and must be at most 10 MB.
Videos may be MP4, MOV, or WebM and must be at most 100 MB, although the server
may enforce a lower plan-specific video limit. Videos are appended as player
URLs and do not accept alt text.

Attachments use the same repository-scoped user-attachment upload endpoint as
GitHub CLI issue and pull request commands. Uploads require write access to the
target repository.

The backend authorization exception for Actions installation credentials is
intentionally out of scope for this repository and remains deferred.

## Installation

```sh
gh extension install github/gh-pr-artifact
```

## Development

```sh
go test ./...
go vet ./...
go build -o gh-pr-artifact .
./gh-pr-artifact --help
```

Pushing a `v*` tag runs the release workflow, which publishes precompiled
binaries for supported platforms. For example:

```sh
git tag v0.1.0
git push origin v0.1.0
```
