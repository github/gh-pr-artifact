## Contributing

[fork]: https://github.com/github/gh-pr-artifact/fork
[pr]: https://github.com/github/gh-pr-artifact/compare

Hi there! We're thrilled that you'd like to contribute to this project. Your help is essential for keeping it great.

Contributions to this project are [released](https://help.github.com/articles/github-terms-of-service/#6-contributions-under-repository-license) to the public under the [project's open source license](LICENSE).

Please note that this project is released with a [Contributor Code of Conduct](CODE_OF_CONDUCT.md). By participating in this project you agree to abide by its terms.

## Prerequisites

- [Go](https://go.dev/doc/install) (version specified in `go.mod`)
- [GitHub CLI](https://cli.github.com/) (`gh`) v2.0+

## Local setup

```sh
# Clone the repository (or your fork)
git clone https://github.com/github/gh-pr-artifact.git
cd gh-pr-artifact

# Download dependencies
go mod download
```

## Build

```sh
go build -o gh-pr-artifact .
```

This produces a `gh-pr-artifact` binary in the current directory.

## Test

```sh
go test ./...
```

To run a single package:

```sh
go test ./pkg/cmd/pr/artifact/publish
```

## Vet

```sh
go vet ./...
```

## Code layout

Commands live in `pkg/cmd/pr/artifact` and use GitHub CLI's public packages (`api`, `pkg/cmdutil`, `pkg/iostreams`, `pkg/httpmock`). `internal/factory` stands in for `cmdutil.Factory`, and the other packages under `internal/` are adapted from [GitHub CLI](https://github.com/cli/cli). When changing adapted code, keep it close to upstream and update [NOTICE](NOTICE) if the adapted sources change.

## Install locally as a `gh` extension

To test your local build as a `gh` CLI extension:

```sh
# Build the binary
go build -o gh-pr-artifact .

# Remove any existing installation
gh extension remove pr-artifact

# Install from the local directory
gh extension install .
```

You can now run `gh pr-artifact` and it will use your locally built version.

## Submitting a pull request

1. [Fork][fork] and clone the repository
1. Create a new branch: `git checkout -b my-branch-name`
1. Make your change and add tests
1. Make sure vet passes: `go vet ./...`
1. Make sure tests pass: `go test ./...`
1. Push to your fork and [submit a pull request][pr]

Here are a few things you can do that will increase the likelihood of your pull request being accepted:

- Write tests.
- Keep your change as focused as possible. If there are multiple changes you would like to make that are not dependent upon each other, consider submitting them as separate pull requests.
- Write a [good commit message](http://tbaggery.com/2008/04/19/a-note-about-git-commit-messages.html).

## Resources

- [How to Contribute to Open Source](https://opensource.guide/how-to-contribute/)
- [Using Pull Requests](https://help.github.com/articles/about-pull-requests/)
- [GitHub Help](https://help.github.com)
