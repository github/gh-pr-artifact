# gh-pr-artifact

`gh-pr-artifact` is a standalone GitHub CLI extension for creating, editing,
viewing, listing, and deleting generic Markdown and embedded HTML pull request
artifacts, including native image and video attachments for Markdown artifacts.

For agent instructions, see the [gh-pr-artifact skill](.github/skills/gh-pr-artifact/SKILL.md).

## Usage

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The target may be a pull request number or URL. A URL selects its own host and
repository; otherwise `--repo`, `GH_REPO`, or the current checkout is used.
`create --commit` defaults to the resolved pull request head OID.

## Creating and editing artifacts

```sh
# Create documents from files, optionally overriding their names.
gh pr-artifact create 123 -R OWNER/REPO report.md 'plan.md#Implementation plan'

# Create a single document from text or stdin.
gh pr-artifact create 123 -R OWNER/REPO --name test-results --body 'All tests passed.'
cat report.md | gh pr-artifact create 123 -R OWNER/REPO --name test-results --body-file -

# Create an embedded HTML artifact from a source file.
gh pr-artifact create 123 -R OWNER/REPO --name coverage --type embedded_html --body-file coverage.html

# Replace artifact 7's body, or append attachments to its existing body.
gh pr-artifact edit 123 7 -R OWNER/REPO --body-file report.md
gh pr-artifact edit 123 7 -R OWNER/REPO --attach screenshot.png
```

`create` (`new`) uses the filename as the default name, removing unsupported
characters. `--name` overrides a single artifact's name; `#<name>` names individual
positional files. Inline bodies and stdin require `--name`. Names must start and
end with ASCII letters or numbers and may contain spaces, periods, hyphens, and
underscores between them.

Creation checks for an existing artifact with the same name and creator across
all commits and refuses to replace it. Use `edit` with the artifact number from
`list`. The old `upsert` command has been removed.

`edit` preserves the artifact's name and commit association. Supply `--commit`
with a full 40- or 64-character lowercase hexadecimal OID to change the association.
For either write command, `--commit ''` writes an unassociated version, which
remains eligible for the default list after new commits.
Artifacts default to `generic`. `create --type embedded_html` publishes HTML source;
the API keeps the type immutable, so `edit` preserves the existing type automatically.
The CLI displays HTML source as text and does not render it. Attachments are supported
only for generic Markdown artifacts.

## Listing artifacts

```sh
gh pr-artifact list 123 --repo OWNER/REPO
gh pr-artifact list https://github.com/OWNER/REPO/pull/123
gh pr-artifact list 123 -R OWNER/REPO --commit all --limit 10
gh pr-artifact list 123 -R OWNER/REPO --json number,name --jq '.[].name'
```

`list` (`ls`) follows pagination automatically. By default it selects versions for
the current PR head, plus unassociated fallbacks. `--commit all` selects the newest
retained version of each artifact regardless of commit; a full commit OID selects
that commit's versions and fallbacks. `--limit` caps the number fetched.

Terminal output shows a count and target summary, then `NUMBER`, `NAME`, `COMMIT`,
and `UPDATED` columns.
Commit OIDs are abbreviated and update times are relative. When piped or
redirected, output is headerless tab-separated rows of number, name, full commit
OID, and RFC 3339 update timestamp. Missing commits or timestamps leave empty
fields. An empty list exits successfully, producing no rows when piped and
`no artifacts found on OWNER/REPO#123` on stderr in a terminal.

## Viewing and deleting artifacts

```sh
gh pr-artifact view 123 7 -R OWNER/REPO
gh pr-artifact view 123 7 -R OWNER/REPO --json body --jq .body
gh pr-artifact delete 123 7 8 -R OWNER/REPO --yes
```

`view` shows metadata and rendered Markdown in a terminal, or fixed metadata
lines followed by `--` and the raw body when piped. Embedded HTML is shown as
source text in a terminal. It defaults to the newest retained version regardless
of commit; `--commit current` or a full OID selects versions the same way as `list`.

Both `list` and `view` support `--json`, `--jq`, and `--template`. Available JSON
fields are `body`, `commitOid`, `createdAt`, `creator`, `id`, `name`, `number`,
`type`, and `updatedAt`. `list` emits an array; `view` emits one object.

`delete` requires confirmation in a terminal and `--yes` when prompting is
unavailable. Deleted artifacts cannot be restored. Successful piped deletion is
silent; terminal confirmations and all deletion failures go to stderr.

## API differences from issue artifacts

PR artifacts support `generic` Markdown and `embedded_html` source. The API does
not expose renaming, edit history, version restoration, or artifact page URLs.
`edit` and `delete` can only target your own named artifacts and refuse ambiguous names. Write commands
require credentials that can identify the authenticated user through `GET /user`.

The backend saves and deletes by name, so existence checks and number-to-name
lookups are not atomic with the mutation. Concurrent changes can affect what a
name identifies. If a create races with another save and the server updates
instead, the CLI reports `updated` with a warning and exits nonzero. An edit that
returns a different artifact number also fails explicitly.

## Write results

When piped, `create` and `edit` emit five tab-separated fields:
`status`, `artifact-number`, `name`, `source`, and `reason`. Successful statuses are
`created` or `updated`. A saved artifact with an attachment failure keeps its
success status but has a nonempty reason and a nonzero exit status. Failed saves
use `failed`. Some validation and preflight errors are reported directly on stderr.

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
gh pr-artifact create 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The extension replaces matching local Markdown destinations with their
uploaded GitHub user-attachment URLs. Relative destinations are resolved
against the `--body-file` directory first, then the current directory. An
attached file that is not referenced in the body is appended to the artifact.
When creating multiple documents, each attachment must be referenced by at least
one document; shared attachments upload only once.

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
target repository. In GitHub Actions on github.com, the extension uses the
PR-artifact upload-grant flow automatically; the feature must be enabled and the
workflow token needs `contents: write` and `pull-requests: write`. Enterprise
Server uploads remain unsupported. A 503 from the artifact save is retried up to
twice, respecting `Retry-After` for up to five seconds per retry.

## Installation

```sh
gh extension install github/gh-pr-artifact
```

## Upgrade

```sh
gh extension upgrade github/gh-pr-artifact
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
