---
name: gh-pr-artifact
description: List, create, or replace Markdown pull request artifacts using the gh-pr-artifact GitHub CLI extension, optionally uploading local screenshots, images, or videos when publishing. Use for discovering PR artifacts or publishing reports, visual comparisons, or recordings, not Actions workflow artifacts, PR comments, or PR descriptions.
---

# List and publish pull request artifacts

Use `gh pr-artifact list` to discover existing artifacts and
`gh pr-artifact upsert` to publish a complete Markdown document under a
stable name on a pull request. Reusing the name replaces the artifact's body;
it does not append to the existing body. This extension does not edit the PR
description or post a comment.

## List existing artifacts

```sh
gh pr-artifact list 123 --repo OWNER/REPO
gh pr-artifact list https://github.com/OWNER/REPO/pull/123
```

`list` is read-only: it does not publish content or upload files. It lists all
artifacts, following pagination automatically. Use it to discover existing names
before choosing a name for an update. Names can repeat; retain artifact numbers
to distinguish entries.

The target is a positive PR number or URL. With a number, prefer an explicit
`--repo [HOST/]OWNER/REPO` (`-R`); otherwise selection uses `GH_REPO` or the current
checkout. A PR URL selects its own host and repository, overriding `--repo`.

Terminal output is a table with `NUMBER`, `NAME`, and `COMMIT` columns, with
commit OIDs abbreviated to seven characters. When piped or redirected, output
is headerless, tab-separated rows of artifact number, name, and full commit OID;
artifact bodies are not printed. An empty list exits successfully, printing
"No artifacts found" in a terminal and nothing when piped. Failures exit nonzero
and report an error on stderr; do not interpret a failed listing as an empty PR.

## Before publishing

1. Identify the target repository, PR, artifact name, complete body, and any
   local attachments. Use a stable name such as `visual-report` for updates.
2. Check installation and authentication:

   ```sh
   gh pr-artifact --help
   gh auth status --hostname github.com
   ```

   Use the target host for authentication checks. If the extension is missing,
   install it with `gh extension install github/gh-pr-artifact` when authorized.
   Attachment uploads require write access to the target repository and are
   not supported on GitHub Enterprise Server. Do not assume an Actions
   installation token can upload attachments.
3. Prepare the body locally and inspect all files for secrets or unintended
   content. Resolve attachment paths before running the command.
4. Follow the user's publishing approval requirements. When confirmation is
   required, show the target, name, exact body, and attachment list and obtain
   approval before executing. `upsert` writes shared content and uploads files;
   there is no dry-run mode.

## Publish a Markdown report

Prefer a file for multiline Markdown:

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name test-report --body-file ./report.md
```

For short text, use `--body`:

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name test-report --body 'Tests passed: 42. No failures.'
```

Supply exactly one of `--body` or `--body-file`. `--body-file -` reads standard
input. The body must be nonblank UTF-8 text without NUL bytes.

The target is a positive PR number or a PR URL. Prefer an explicit `--repo
[HOST/]OWNER/REPO` with a number to avoid publishing to the wrong checkout.
A PR URL selects its own host and repository, overriding repository selection.
Otherwise repository selection uses `--repo`, `GH_REPO`, or the current checkout.

`--name` must start and end with an ASCII letter or digit. Between them it may
contain ASCII letters, digits, spaces, periods, hyphens, and underscores.

The artifact is associated with the resolved PR head commit by default. To
associate results with the commit actually tested, pass `--commit` with its
full 40- or 64-character lowercase hexadecimal OID; abbreviated SHAs are invalid.
Always supply the entire desired body when updating an existing artifact.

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
gh pr-artifact upsert 123 --repo OWNER/REPO \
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
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name visual-report --body 'Updated login form.' \
  --attach './screenshots/after.png#Login form after the change'
```

Image alt text already present in the body is preserved. Videos accept no
`#alt text`. To append a playable recording, attach it without a body reference:

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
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

Check both the exit status and output. In non-TTY output, `upsert` emits
five tab-separated fields, not JSON:

```text
status    artifact-number    name    source    reason
```

`source` is the body file path, `-` for stdin, or empty for `--body`. Empty
fields are significant. Full success has status `saved`, an artifact number,
an empty reason, and exit status zero. Validation errors may instead be
reported on stderr without a tab-separated record.

Uploads stop at the first failure. If no file uploaded, an upload failure
prevents the artifact save. If some files uploaded, the extension still tries
to save the body with those successful uploads. A saved artifact with an
attachment failure has status `saved` with a nonempty reason and a nonzero
exit status. Report it as partial success, not as a completed publication.
References to failed or unattempted uploads remain unchanged.

A failed save can leave already uploaded files orphaned. Uploads cannot be
undone through this extension, and retrying can upload the same files again.
Do not blindly retry a failed or partial publication. Inspect the error and
saved artifact, fix the cause, and follow approval requirements for a corrected
publication. Report the artifact number, name, target PR, and any remaining
failure; do not invent an artifact URL from its number.
