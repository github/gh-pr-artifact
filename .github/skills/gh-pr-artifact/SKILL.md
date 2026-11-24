---
name: gh-pr-artifact
description: Create, edit, view, list, or delete generic Markdown and embedded HTML pull request artifacts using the gh-pr-artifact GitHub CLI extension, optionally uploading local screenshots, images, or videos for Markdown artifacts. Use for managing PR reports, visual comparisons, or recordings, not Actions workflow artifacts, PR comments, or PR descriptions.
---

# Manage pull request artifacts

Use `gh pr-artifact list` to discover existing artifacts and
`gh pr-artifact create` to publish a complete Markdown or embedded HTML document under a stable
name. Use `edit` with the artifact number to replace its body or append
attachments. `view` reads an artifact and `delete` removes it. The old `upsert`
command is no longer available. This extension does not edit the PR description
or post a comment.

## List existing artifacts

```sh
gh pr-artifact list 123 --repo OWNER/REPO
gh pr-artifact list https://github.com/OWNER/REPO/pull/123
gh pr-artifact list 123 --repo OWNER/REPO --commit all
```

`list` is read-only: it does not publish content or upload files. It lists all
artifacts selected for the current PR head plus unassociated fallbacks, following
pagination automatically. Use `--commit all` to find the newest retained version
of each artifact across commits, including artifacts that no longer appear in the
default view. `--commit current` or a full commit OID selects that commit's versions
and fallbacks. `--limit N` caps the number fetched. Names can repeat across creators;
retain artifact numbers to distinguish entries.

The target is a positive PR number or URL. With a number, prefer an explicit
`--repo [HOST/]OWNER/REPO` (`-R`); otherwise selection uses `GH_REPO` or the current
checkout. A PR URL selects its own host and repository, overriding `--repo`.

Terminal output shows a count and target summary followed by a table with
`NUMBER`, `NAME`, `COMMIT`, and `UPDATED` columns. Commit OIDs are abbreviated to
seven characters and update times are relative. When piped or redirected, output
is headerless, tab-separated rows of artifact number, name, full commit OID, and
RFC 3339 update timestamp. Missing commits or timestamps leave empty fields;
artifact bodies are not printed. An empty list exits successfully, printing
`no artifacts found on OWNER/REPO#123` on stderr in a terminal and nothing when
piped. Failures exit nonzero and report an error on stderr; do not interpret a
failed listing as an empty PR.

## View an artifact

```sh
gh pr-artifact view 123 7 --repo OWNER/REPO
gh pr-artifact view 123 7 --repo OWNER/REPO --json body --jq .body
```

`view` defaults to the newest retained version regardless of commit. Use
`--commit current` or a full OID to select versions as in `list`. Terminal output
renders Markdown with metadata; embedded HTML is shown as source text. Piped output
has fixed metadata lines, a `--` separator, and the raw body.

`list` and `view` support `--json fields`, `--jq expression`, and
`--template template`. JSON fields are `body`, `commitOid`, `createdAt`, `creator`,
`id`, `name`, `number`, `type`, and `updatedAt`. A list is an array; a view is an object.
Read operations do not publish shared content.

## Before publishing

1. Identify the target repository, PR, artifact name or number, complete body,
   and any local attachments. List existing artifacts before deciding between
   `create` and `edit`.
2. Check installation and authentication:

   ```sh
   gh pr-artifact --help
   gh auth status --hostname github.com
   ```

   Use the target host for authentication checks. If the extension is missing,
   install it with `gh extension install github/gh-pr-artifact` when authorized.
   Attachment uploads require write access to the target repository and are
   not supported on GitHub Enterprise Server. In GitHub Actions on github.com,
   uploads use the PR-artifact grant flow and require the upload feature flag plus
   `contents: write` and `pull-requests: write` workflow permissions.
3. Prepare the body locally and inspect all files for secrets or unintended
   content. Resolve attachment paths before running the command.
4. Follow the user's publishing approval requirements. When confirmation is
   required, show the target, name, exact body, and attachment list and obtain
   approval before executing. `create` and `edit` write shared content and upload
   files; there is no dry-run mode.

## Publish a Markdown or HTML report

Prefer a file for multiline Markdown:

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name test-report --body-file ./report.md
```

For short text, use `--body`:

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name test-report --body 'Tests passed: 42. No failures.'

# Publish HTML source as an embedded HTML artifact.
gh pr-artifact create 123 --repo OWNER/REPO \
  --name coverage --type embedded_html --body-file ./coverage.html
```

Supply exactly one of `--body` or `--body-file`. `--body-file -` reads standard
input. Inline bodies and stdin require `--name`. The body must be nonblank UTF-8
text without NUL bytes. Artifacts default to `generic`; `--type embedded_html`
sets the immutable artifact type. The CLI shows HTML source as text and does not
render it. File attachments are supported only for generic Markdown artifacts.

Alternatively, pass positional files, optionally using `#<name>` per file:

```sh
gh pr-artifact create 123 --repo OWNER/REPO report.md 'plan.md#Implementation plan'
```

Do not combine positional files with body flags. Filenames supply default names,
with unsupported characters removed; `--name` can override one file's name.
When creating several documents, every attachment must be referenced by at least
one document. Shared attachments upload only once.

The target is a positive PR number or a PR URL. Prefer an explicit `--repo
[HOST/]OWNER/REPO` with a number to avoid publishing to the wrong checkout.
A PR URL selects its own host and repository, overriding repository selection.
Otherwise repository selection uses `--repo`, `GH_REPO`, or the current checkout.

`--name` must start and end with an ASCII letter or digit. Between them it may
contain ASCII letters, digits, spaces, periods, hyphens, and underscores.

The artifact is associated with the resolved PR head commit by default. To
associate results with the commit actually tested, pass `--commit` with its
full 40- or 64-character lowercase hexadecimal OID; abbreviated SHAs are invalid.
Pass `--commit ''` to write an unassociated version that remains eligible for the
default view after new commits.

## Edit an existing artifact

```sh
gh pr-artifact edit 123 7 --repo OWNER/REPO --body-file ./report.md
gh pr-artifact edit 123 7 --repo OWNER/REPO --attach ./screenshots/after.png
```

`create` refuses an existing artifact with the same name and creator, checking
across commits. `edit` requires an existing artifact number, preserves its name,
type, and commit association, and replaces the complete body when a body flag is
supplied. With only `--attach`, it appends attachments to the current body.
`--commit` changes the association; an empty value removes it.

PR API writes are name-based and limited to your own artifacts. The CLI checks
ownership using the authenticated user and refuses ambiguous names. Credentials
must support `GET /user`; installation-only credentials cannot be identified this
way. Existence checks and number-to-name lookups are not atomic with writes or
deletions; concurrent changes can affect what a name identifies. If a create
updates an artifact that appeared after its check, it reports `updated`
with a warning and exits nonzero; do not retry blindly.

Renaming, edit history, restoration, and artifact page URLs are not exposed by
the PR API. Do not invent URLs or emulate a rename by creating and deleting
artifacts.

## Delete artifacts

```sh
gh pr-artifact delete 123 7 8 --repo OWNER/REPO --yes
```

Obtain any required user approval for the exact target artifacts before deleting.
Deletion cannot be undone. In a terminal, omitting `--yes` prompts for confirmation;
when prompting is unavailable, `--yes` is required. Only your own unambiguous named
artifacts can be deleted. Successful piped deletion is silent; terminal success
messages and all deletion failures go to stderr. Multiple deletions can partially
succeed: check the exit status and reported artifact numbers before retrying.

## Include images or videos

For example, with `report.md` and `screenshots/` in the working directory:

```md
# Visual report

## Before

![Login form before the change](./screenshots/before.png)

## After

![Login form after the change](./screenshots/after.png)
```

Publish the body and explicitly attach each file:

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name visual-report --body-file ./report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

Local Markdown links do not upload files by themselves. Repeat `--attach` for
each file; do not pass a comma-separated list. Attachment flag paths resolve
from the working directory. Relative Markdown destinations match against the
body file's directory first, then the working directory. With `--body` or stdin,
they resolve from the working directory.

The extension replaces matching Markdown destinations with native GitHub
user-attachment URLs. An uploaded file with no rewritten reference is appended.
For an appended image, supply alt text with a quoted argument:

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name visual-report --body 'Updated login form.' \
  --attach './screenshots/after.png#Login form after the change'
```

Image alt text already present in the body is preserved. Videos accept no
`#alt text`. To append a playable recording, attach it without a body reference:

```sh
gh pr-artifact create 123 --repo OWNER/REPO \
  --name demo --body 'Login flow recording.' --attach ./demo.mp4
```

A standalone inline image-style reference to a video, such as
`![](./demo.mp4)` in its own paragraph, becomes a bare player URL. An ordinary
link stays a link. Do not use reference-style image syntax for videos; it is
rejected. Paths inside code fences and inline code are not rewritten.

| Constraint | Limit |
|---|---|
| Attachments per command | 50; each must identify a distinct file |
| Images | PNG, JPG, JPEG, GIF, WebP, SVG; at most 10 MiB each |
| Videos | MP4, MOV, WebM; at most 100 MiB each; server limits may be lower |
| Local files | Nonempty regular files; no directories or stdin |

## Verify the result and handle failures

Check both the exit status and output. In non-TTY output, `create` and `edit` emit
five tab-separated fields, not JSON:

```text
status    artifact-number    name    source    reason
```

`source` is the body file path, `-` for stdin, or empty for `--body`. Empty
fields are significant. Full success has status `created` or `updated`, an
artifact number, an empty reason, and exit status zero. Validation errors may instead be
reported on stderr without a tab-separated record.

Uploads stop at the first failure. If no file uploaded, an upload failure
prevents the artifact save. If some files uploaded, the extension still tries
to save the body with those successful uploads. A saved artifact with an
attachment failure keeps status `created` or `updated` with a nonempty reason and
a nonzero exit status. Report it as partial success, not as a completed publication.
References to failed or unattempted uploads remain unchanged.

An artifact save that returns HTTP 503 is retried up to twice. If all attempts
fail, inspect the reported error and the saved artifact before deciding whether
to retry manually.

A failed save can leave already uploaded files orphaned. Uploads cannot be
undone through this extension, and retrying can upload the same files again.
Do not blindly retry a failed or partial publication. Inspect the error and
saved artifact, fix the cause, and follow approval requirements for a corrected
publication. Report the artifact number, name, target PR, and any remaining
failure; do not invent an artifact URL from its number.
