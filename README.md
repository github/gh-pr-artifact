# gh-pr-artifact

`gh-pr-artifact` is a standalone GitHub CLI extension for creating or replacing
named Markdown pull request artifacts, including native image and video
attachments.

```sh
gh pr-artifact upsert 123 --repo OWNER/REPO \
  --name visual-report --body-file report.md \
  --attach ./screenshots/before.png \
  --attach ./screenshots/after.png
```

The target may be a pull request number or URL. A URL selects its own host and
repository; otherwise `--repo`, `GH_REPO`, or the current checkout is used.
`--commit` defaults to the resolved pull request head OID.

Attachments use the pull-request-scoped reservation endpoint and never fall
back to the generic uploader. HTTP API debug logging is disabled so upload
grants and token-bearing URLs are not emitted.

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
