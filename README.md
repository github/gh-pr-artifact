# gh-pr-artifact

`gh-pr-artifact` is a standalone GitHub CLI extension for publishing, editing,
viewing, listing, and deleting pull request artifacts: generic Markdown and
embedded HTML documents attached to a pull request, including native image and
video attachments for Markdown artifacts. Its commands follow `gh issue artifact`.

Pull request artifacts are in public preview and subject to change. Access
during the preview is granted per user.

## Installation

```sh
gh extension install github/gh-pr-artifact
```

Requires the [GitHub CLI](https://cli.github.com/) (`gh`) v2.0+.

### Upgrade

```sh
gh extension upgrade github/gh-pr-artifact
```

## AI agent integration

Install the gh-pr-artifact skill so your AI coding agent knows how to work with
pull request artifacts and the `gh pr-artifact` CLI:

```sh
gh skill install github/gh-pr-artifact
```

## Quick start

```sh
# Publish a Markdown report to pull request 123 in the current repository
gh pr-artifact publish 123 report.md

# List the pull request's artifacts
gh pr-artifact list 123

# View artifact 7
gh pr-artifact view 123 7

# Update your report with a new version
gh pr-artifact edit 123 report.md --body-file report.md
```

## Usage

The pull request may be a number or URL. A URL selects its own host and
repository; otherwise `--repo`, `GH_REPO`, or the current checkout is used.
Commands that act on existing artifacts take a pull request and artifact
numbers, or artifact URLs such as
`https://github.com/OWNER/REPO/pull/123/artifacts/7`. Artifact URLs must all be on
one pull request, and repeats are refused. A number selects any artifact on the
pull request. `edit` and `delete` also accept the name of one of your own
artifacts in place of a number: a value made up only of digits is a number, and
anything else is a name.

## Publishing artifacts

```sh
# Publish documents from files, optionally overriding their names.
gh pr-artifact publish 123 -R OWNER/REPO report.md 'plan.md#Implementation plan'

# Publish an HTML document from a file.
gh pr-artifact publish 123 -R OWNER/REPO coverage.html

# Publish a single document from text or stdin.
gh pr-artifact publish 123 -R OWNER/REPO --name test-results --body 'All tests passed.'
cat report.md | gh pr-artifact publish 123 -R OWNER/REPO --name test-results --body-file -
```

`publish` creates or updates one artifact per file by name. If you already have
an artifact with the name, a new version replaces its content and the result is
`updated`; otherwise the artifact is `created`. Other users' artifacts with the
same name are never touched. Each publish is a single atomic request, and it
works with installation tokens such as `GITHUB_TOKEN`.

Each artifact is named after the file with
unsupported characters removed (`plan (1).md` becomes `plan 1.md`). `#<name>`
names an individual file, and `--name` names a single artifact. `--body` and
`--body-file -` require `--name`.

The API checks names: they must start and end with a letter or number, and may
contain letters, numbers, combining marks, spaces, periods, hyphens, and
underscores, including Unicode. Avoid names made up only of ASCII digits, since
`edit` and `delete` read those as artifact numbers. Content must be nonblank UTF-8
text; binary content is refused.

Documents are saved as `generic`, and `.html` or `.htm` files as `embedded_html`.
`--type generic|embedded_html` sets the type of every document instead. The type
can't change, so publishing a different type under an existing name fails.
Attachments are supported only for generic
Markdown documents.

Each artifact is associated with the resolved pull request head commit unless
`--commit` supplies a full 40- or 64-character lowercase hexadecimal OID.
`--commit ''` publishes an unassociated version, which remains in the default
list after new commits.

To undo an unintended update, restore the previous version with
`edit --restore-version`.

## Editing artifacts

```sh
# Replace artifact 7's content, or append attachments to it.
gh pr-artifact edit 123 7 -R OWNER/REPO --body-file report.md
gh pr-artifact edit 123 7 -R OWNER/REPO --attach screenshot.png

# Associate artifact 7 with another commit.
gh pr-artifact edit 123 7 -R OWNER/REPO --commit 6dcb09b5b57875f334f61aebed695e2e4193db5e

# Restore an earlier version.
gh pr-artifact edit https://github.com/OWNER/REPO/pull/123/artifacts/7 --restore-version 2

# Replace the content of your artifact named test-results.
gh pr-artifact edit 123 test-results -R OWNER/REPO --body-file test-results.md
```

`edit` updates any artifact on the pull request by number, or your own artifact
by name; each edit saves a new version. Only the content and commit association change; the name and type
never do. The commit association is kept unless `--commit` is set. The API
can change an association but can't remove one, so `--commit ''` is refused.

With only `--attach`, attachments are appended to the current Markdown content.
`--restore-version` saves an earlier version's content, and its commit
association when it has one, as a new version. Restoring a version that already
matches the artifact saves nothing and reports `skipped`.

By name, `--body`, `--body-file`, and `--commit` go straight to the API, which
finds your artifact and refuses an ambiguous name. They work with installation
tokens, such as `GITHUB_TOKEN` in Actions. The API only gets artifacts by number,
so `--attach` and `--restore-version` first look up your artifact's number by
listing the pull request's artifacts, which requires credentials that support
`GET /user`.

## Listing artifacts

```sh
gh pr-artifact list 123 --repo OWNER/REPO
gh pr-artifact list https://github.com/OWNER/REPO/pull/123
gh pr-artifact list 123 -R OWNER/REPO --commit all --limit 10
gh pr-artifact list 123 -R OWNER/REPO --type embedded_html
gh pr-artifact list 123 -R OWNER/REPO --json number,name --jq '.[].name'
```

`list` (`ls`) follows pagination automatically. By default it selects versions for
the current PR head, plus unassociated fallbacks. `--commit all` selects the newest
retained version of each artifact regardless of commit; a full commit OID selects
that commit's versions and fallbacks. `--type` filters by type, and `--limit`
caps the number listed.

Terminal output shows a count and target summary, then `NUMBER`, `NAME`, `TYPE`,
`COMMIT`, and `UPDATED` columns. Commit OIDs are abbreviated and update times are
relative. When piped or redirected, output is headerless tab-separated rows of
number, name, type, full commit OID, and RFC 3339 update timestamp. Missing
commits or timestamps leave empty fields. An empty list exits successfully,
producing no rows when piped and `no artifacts found on OWNER/REPO#123` on stderr
in a terminal. In a terminal, `list` and `view` use your configured pager.

## Viewing artifacts

```sh
gh pr-artifact view 123 7 -R OWNER/REPO
gh pr-artifact view 123 7 -R OWNER/REPO --version 2
gh pr-artifact view https://github.com/OWNER/REPO/pull/123/artifacts/7 --web
gh pr-artifact view 123 7 -R OWNER/REPO --json body --jq .body
```

`view` takes artifact numbers only, since the API only gets artifacts by number.
It shows the artifact's name, type, commit, creator, last editor, content,
and edit history in a terminal, with Markdown rendered and HTML shown as source.
When piped, it prints fixed `name`, `number`, `version`, `type`, `commit`,
`creator`, `created`, `updated-by`, `updated`, and `url` lines, then `--` and the
raw body. `--version` shows an earlier version from the edit history, and `--web`
opens the artifact's page on GitHub.

Both `list` and `view` support `--json`, `--jq`, and `--template`. Available JSON
fields are `body`, `commitOid`, `createdAt`, `creator`, `id`, `name`, `number`,
`type`, `updatedAt`, `updatedByActor`, and `url`. `view` also offers `versions`,
the edit history newest first, each with `version`, `name`, `body`, `commitOid`,
`actor`, and `createdAt`. `list` emits an array; `view` emits one object.

## Deleting artifacts

```sh
gh pr-artifact delete 123 7 8 -R OWNER/REPO --yes
gh pr-artifact delete 123 test-results -R OWNER/REPO --yes
```

`delete` deletes any artifact on the pull request by number, or your own
artifact by name. Names go straight to the API, which refuses an ambiguous name. It requires
confirmation in a terminal and `--yes` when prompting is unavailable, including
when `GH_PROMPT_DISABLED` is set or prompts are disabled in gh's config. Declining
the prompt exits with status 2. Deleted artifacts cannot be restored. Successful
piped deletion is silent; terminal confirmations and all deletion failures go to
stderr, with piped failures as `<number-or-name>: <reason>`.

## Differences from issue artifacts

PR artifacts support `generic` Markdown and `embedded_html` documents, but not
links or plans. Each version can be associated with a commit, which `list` uses to
select versions. The API can't rename artifacts, remove a commit association,
or filter by type, so `edit` has no `--name`, and `list --type` filters
client-side. The API doesn't return artifact page URLs, so the extension
builds them from the pull request and artifact number.

## Write results

When piped, `publish` and `edit` emit five tab-separated fields:
`status`, `artifact-number`, `name`, `source`, and `reason`. `source` is the file
path as typed, without any `#<name>`. Successful statuses are
`created`, `updated`, or `restored`; `skipped` means nothing needed saving. A saved
artifact with an attachment failure keeps its success status but has a nonempty
reason and a nonzero exit status. Failed saves use `failed`. Usage errors are
reported on stderr followed by the command's usage.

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
gh pr-artifact publish 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The extension replaces matching local Markdown destinations with their
uploaded GitHub user-attachment URLs. Relative destinations are resolved
against the `--body-file` directory first, then the current directory. An
attached file that is not referenced in the body is appended to the artifact.
When publishing multiple documents, each attachment must be referenced by at least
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
PR-artifact upload-grant flow automatically; the workflow token needs
`contents: write` and `pull-requests: write`. In a codespace on github.com, the
extension also uses the grant flow when it authenticates with a GitHub App user
token (`ghu_` prefix) from any source, such as the codespace's `GITHUB_TOKEN`
or a copy of it in `GH_TOKEN`; other tokens, such as a personal access token,
upload without a grant.
Enterprise Server uploads remain unsupported.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup and testing instructions.

## License

This project is licensed under the terms of the MIT open source license. Please
refer to the [LICENSE](LICENSE) file for the full terms. It includes source
adapted from [GitHub CLI](https://github.com/cli/cli); see [NOTICE](NOTICE).

## Maintainers

See [CODEOWNERS](CODEOWNERS)

## Support

See [SUPPORT.md](SUPPORT.md)
