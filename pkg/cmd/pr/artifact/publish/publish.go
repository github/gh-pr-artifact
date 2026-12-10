package publish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/internal/text"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/shared"
	"github.com/spf13/cobra"
)

// PublishOptions holds the flags and dependencies of gh pr-artifact publish.
type PublishOptions struct {
	IO         *iostreams.IOStreams
	HttpClient func() (*http.Client, error)
	BaseRepo   func() (ghrepo.Interface, error)
	Client     func() (client.ArtifactClient, error)

	PullNumber int
	// Sources are the artifacts to publish, in argument order, which is the
	// order they are published in.
	Sources []source
	// Type is the type of every document, from --type. Empty gives each
	// document the type its source implies: embedded_html for a .html or .htm
	// file, and generic otherwise.
	Type string
	// CommitOID is the commit from --commit that every version is associated
	// with, where empty saves unassociated versions, or nil to use the pull
	// request's head commit.
	CommitOID *string

	AttachFlag *attachments.Flag
	Assets     []attachments.UserAsset
}

// sourceKind is where an artifact's content comes from.
type sourceKind int

const (
	// fromFile is a file argument, or --body-file with a path.
	fromFile sourceKind = iota
	// fromStdin is --body-file -.
	fromStdin
	// fromBodyFlag is --body.
	fromBodyFlag
)

// source is one artifact to publish, as the command line gave it.
type source struct {
	kind sourceKind
	// arg is the file path or "-" as typed, which result lines show as the
	// source. It is empty for --body.
	arg string
	// name is the name typed with #<name> or --name, or empty for the name gh
	// gives it.
	name string
	// body is --body's text.
	body string
	// bodyFile reports whether a file came from --body-file, which takes its
	// path as typed, so its artifact can't be named with #<name>.
	bodyFile bool
}

// artifactType returns the type of the source's artifact: the type from
// --type when typeFlag is set. Without it, a .html or .htm file is an HTML
// document, and any other document is generic.
func (s source) artifactType(typeFlag string) string {
	switch {
	case typeFlag != "":
		return typeFlag
	case s.kind == fromFile && shared.IsHTMLFile(s.arg):
		return client.TypeEmbeddedHTML
	}
	return client.TypeGeneric
}

// NewCmdPublish creates the gh pr-artifact publish command.
func NewCmdPublish(f *factory.Factory, runF func(*PublishOptions) error) *cobra.Command {
	opts := &PublishOptions{
		IO:         f.IOStreams,
		HttpClient: f.HttpClient,
	}

	var body, bodyFile, name string

	cmd := &cobra.Command{
		Use:   "publish {<pull-request-number> | <pull-request-url>} [<file>[#<name>]]...",
		Short: "Create or update pull request artifacts by name (preview)",
		Long: heredoc.Docf(`
			Publish one artifact for each file, creating it or updating it by name. If you
			already have an artifact with the name, its content is replaced by a new
			version; otherwise a new artifact is created. Other users' artifacts with the
			same name are never touched.

			A file becomes a document named after the file; add %[1]s#<name>%[1]s to choose a
			different name. A %[1]s.html%[1]s or %[1]s.htm%[1]s file becomes an HTML document.

			Artifact names can't contain some characters, such as parentheses. When a
			file's name has them, they're removed: %[1]splan (1).md%[1]s is named %[1]splan 1.md%[1]s.

			Use %[1]s--body%[1]s to publish a single document from text, or %[1]s--body-file%[1]s to
			publish one artifact from a file (%[1]s-%[1]s reads standard input). %[1]s--name%[1]s sets its name.

			Documents are saved as %[1]sgeneric%[1]s, and HTML documents as %[1]sembedded_html%[1]s. Use
			%[1]s--type%[1]s to set the type of every document instead, whatever the file
			extension.

			An artifact's type can't change, so publishing a different type under an
			existing name fails. Each version is associated with the pull request's head
			commit unless %[1]s--commit%[1]s is set. An earlier version can be restored with
			%[1]sedit --restore-version%[1]s.
		`, "`"),
		Example: heredoc.Doc(`
			# Publish a document from a file
			$ gh pr-artifact publish 123 test-report.md

			# Publish documents from two files, naming the first
			$ gh pr-artifact publish 123 'docs/plan.md#Implementation plan' notes.md

			# Publish an HTML document from a file
			$ gh pr-artifact publish 123 coverage.html

			# Publish a document from standard input
			$ cat results.log | gh pr-artifact publish 123 --body-file - --name 'Test results'

			# Upload an image that the document references
			$ gh pr-artifact publish 123 visual-report.md --attach ./screenshots/after.png
		`),
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			opts.PullNumber, opts.BaseRepo, err = shared.ParsePullArg(args[0], f.BaseRepo)
			if err != nil {
				return cmdutil.FlagErrorWrap(err)
			}

			// An empty --body-file names no file, as in gh issue create.
			bodySet := cmd.Flags().Changed("body")
			bodyFileSet := bodyFile != ""
			nameSet := cmd.Flags().Changed("name")
			if err := cmdutil.MutuallyExclusive("specify only one of `--body` or `--body-file`", bodySet, bodyFileSet); err != nil {
				return err
			}

			fileArgs := args[1:]
			switch {
			case len(fileArgs) == 0 && !bodySet && !bodyFileSet:
				return cmdutil.FlagErrorf("specify a file, or use `--body` or `--body-file`")
			case len(fileArgs) > 0 && (bodySet || bodyFileSet):
				return cmdutil.FlagErrorf("specify files or one of `--body` and `--body-file`, not both")
			case nameSet && len(fileArgs) > 1:
				return cmdutil.FlagErrorf("`--name` can only be used when publishing one artifact")
			case nameSet && name == "":
				return cmdutil.FlagErrorf("`--name` cannot be blank")
			}
			if opts.CommitOID != nil {
				if err := shared.ValidateCommit(*opts.CommitOID, false); err != nil {
					return err
				}
			}

			// Standard input is only read with --body-file -, so a stdin that
			// never closes can't hang the command.
			switch {
			case bodySet || bodyFile == "-":
				if !nameSet {
					return cmdutil.FlagErrorf("`--name` is required with `--body` or `--body-file -`")
				}
				if !bodySet {
					opts.Sources = []source{{kind: fromStdin, arg: "-", name: name}}
					break
				}
				if strings.TrimSpace(body) == "" {
					return cmdutil.FlagErrorf("`--body` cannot be blank")
				}
				if !shared.IsText(body) {
					return cmdutil.FlagErrorf("`--body` is not valid UTF-8 text")
				}
				opts.Sources = []source{{kind: fromBodyFlag, name: name, body: body}}
			case bodyFileSet:
				opts.Sources = []source{{kind: fromFile, arg: bodyFile, name: name, bodyFile: true}}
			default:
				for _, arg := range fileArgs {
					s, err := parseSource(arg)
					if err != nil {
						return err
					}
					opts.Sources = append(opts.Sources, s)
				}
				if nameSet {
					// Earlier validation guarantees exactly one positional source.
					if opts.Sources[0].name != "" {
						return cmdutil.FlagErrorf("specify the name with `#<name>` or `--name`, not both")
					}
					opts.Sources[0].name = name
				}
			}

			// --attach needs at least one artifact whose type supports
			// attachments. HTML documents don't, since --attach only rewrites
			// Markdown.
			if opts.AttachFlag.Changed() && !slices.ContainsFunc(opts.Sources, func(s source) bool { return shared.SupportsAttachments(s.artifactType(opts.Type)) }) {
				return cmdutil.FlagErrorf("`--attach` can't be used with HTML artifacts")
			}

			opts.Assets, err = opts.AttachFlag.UserAssets()
			if err != nil {
				return err
			}
			opts.Client = shared.ClientFunc(f)

			if runF != nil {
				return runF(opts)
			}
			return publishRun(opts)
		},
	}

	cmd.Flags().StringVarP(&body, "body", "b", "", "Content for a single document")
	cmd.Flags().StringVarP(&bodyFile, "body-file", "F", "", "Read content for a single artifact from `file` (use \"-\" to read from standard input)")
	cmd.Flags().StringVar(&name, "name", "", "Name for a single artifact")
	cmdutil.StringEnumFlag(cmd, &opts.Type, "type", "", "", client.Types, "Type for documents")
	cmdutil.NilStringFlag(cmd, &opts.CommitOID, "commit", "", "Associate with a full commit `OID` (defaults to the PR head; an explicit empty value is unassociated)")
	opts.AttachFlag = attachments.AddFlag(cmd)

	return cmd
}

// parseSource reads one file argument. A name can follow it after `#`, split
// the way --attach splits its alt text.
func parseSource(arg string) (source, error) {
	path, name := attachments.SplitFileArg(arg)
	// Only --body-file reads standard input, and "-" is how a result line
	// names it.
	if path == "-" {
		return source{}, cmdutil.FlagErrorf("cannot publish an artifact from `-`; use `--body-file -` to read standard input")
	}
	if path != arg && name == "" {
		return source{}, cmdutil.FlagErrorf("artifact name after `#` cannot be blank in %q", arg)
	}
	return source{kind: fromFile, arg: path, name: name}, nil
}

// artifact is one artifact ready to publish.
type artifact struct {
	source       source
	artifactType string
	name         string
	body         string
	// dir is the directory of the file body was read from, which --attach
	// resolves the body's Markdown references against first, or "" for
	// content from no file.
	dir string
	// attachErr is why some of the document's --attach files didn't upload.
	// skip is set when none of them did, so the document isn't saved.
	attachErr error
	skip      bool
}

func publishRun(opts *PublishOptions) error {
	repo, err := opts.BaseRepo()
	if err != nil {
		return err
	}

	// Every artifact is read and checked before any request, so a file that
	// can't be used fails the whole command and nothing is published.
	artifacts := make([]artifact, 0, len(opts.Sources))
	names := map[string]bool{}
	for _, s := range opts.Sources {
		a, err := readSource(s, opts.IO.In, opts.Type)
		if err != nil {
			return err
		}
		// Publishing by name twice would replace the first artifact with the
		// second.
		if names[a.name] {
			return fmt.Errorf("multiple artifacts use name %q; choose distinct names with `#<name>`", a.name)
		}
		names[a.name] = true
		artifacts = append(artifacts, a)
	}

	c, err := opts.Client()
	if err != nil {
		return err
	}

	pull, err := c.PullRequest(repo, opts.PullNumber)
	if err != nil {
		return err
	}
	commitOID := pull.HeadOID
	if opts.CommitOID != nil {
		commitOID = *opts.CommitOID
	}

	if len(opts.Assets) > 0 {
		uploader, err := shared.NewUploader(opts.HttpClient, repo, pull)
		if err != nil {
			return err
		}
		if err := attach(opts, uploader, artifacts); err != nil {
			return err
		}
	}

	pullRef := fmt.Sprintf("%s#%d", ghrepo.FullName(repo), opts.PullNumber)
	cs := opts.IO.ColorScheme()
	failed := false
	for _, a := range artifacts {
		result := shared.Result{Name: text.RemoveExcessiveWhitespace(a.name), Source: a.source.arg}
		if a.skip {
			shared.PrintFailure(opts.IO, result, publishAction(a), a.attachErr)
			failed = true
			continue
		}

		published, created, err := c.Publish(repo, opts.PullNumber, a.artifactType, a.name, a.body, commitOID)
		if err != nil {
			shared.PrintFailure(opts.IO, result, publishAction(a), err)
			failed = true
			continue
		}

		result.Number = published.Number
		result.Name = text.RemoveExcessiveWhitespace(published.Name)
		status, verb := "updated", "Updated"
		if created {
			status, verb = "created", "Created"
		}
		message := fmt.Sprintf("%s artifact %d (%s) on %s", verb, published.Number, result.Name, pullRef)
		if a.attachErr != nil {
			shared.PrintPartialFailure(opts.IO, status, result, message, a.attachErr)
			failed = true
			continue
		}
		shared.PrintSuccess(opts.IO, status, result, cs.SuccessIcon(), message)
	}

	if failed {
		return cmdutil.SilentError
	}
	return nil
}

// readSource reads an artifact's content and works out its type and name.
// typeFlag is the type from --type, or empty without it.
func readSource(s source, stdin io.ReadCloser, typeFlag string) (artifact, error) {
	a := artifact{source: s, artifactType: s.artifactType(typeFlag), name: s.name}
	switch s.kind {
	case fromBodyFlag:
		a.body = s.body
	case fromStdin:
		body, _, err := shared.ReadContent(s.arg, stdin)
		if err != nil {
			return a, fmt.Errorf("failed to read artifact content from standard input: %w", err)
		}
		a.body = body
	case fromFile:
		content, dir, err := shared.ReadContent(s.arg, stdin)
		if err != nil {
			return a, fmt.Errorf("failed to read artifact content from %s: %w", s.arg, err)
		}
		a.body, a.dir = content, dir
		if a.name == "" {
			a.name = nameFromFile(s.arg)
			if a.name == "" {
				hint := "name it with `#<name>` or `--name`"
				if s.bodyFile {
					hint = "name it with `--name`"
				}
				return a, fmt.Errorf("cannot derive an artifact name from %s: the file name has no letters or numbers; %s", s.arg, hint)
			}
		}
	}
	return a, nil
}

// nameFromFile returns the name gh gives an artifact from a file: its base
// name, as typed rather than a symlink's target, cleaned up to fit the
// server's rule for names, since the user didn't type it. Names may contain
// letters, numbers, accent marks, spaces, ".", "-" and "_", and must start
// and end with a letter or number. Other characters are removed, then the
// ends are trimmed, so "plan (1).md" becomes "plan 1.md" and "_draft.md"
// becomes "draft.md". The result is empty when the file name has no letters
// or numbers.
func nameFromFile(path string) string {
	name := strings.Map(func(r rune) rune {
		if isLetterOrNumber(r) || unicode.IsMark(r) || strings.ContainsRune(" .-_", r) {
			return r
		}
		return -1
	}, filepath.Base(path))
	return strings.TrimFunc(name, func(r rune) bool { return !isLetterOrNumber(r) })
}

func isLetterOrNumber(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// attach uploads the --attach files, each once, and points every Markdown
// document at the files it references. Artifacts whose type doesn't support
// attachments, such as HTML documents, are left out. With one Markdown
// document, the files it doesn't reference are appended to it.
//
// Uploads can't be undone, so a document is saved if any of its files
// uploaded, even when another failed, and that failure is the reason on its
// result line. A document none of whose files uploaded isn't saved.
func attach(opts *PublishOptions, uploader *attachments.Uploader, artifacts []artifact) error {
	var docs []attachments.Document
	var indexes []int
	for i, a := range artifacts {
		if !shared.SupportsAttachments(a.artifactType) {
			continue
		}
		docs = append(docs, attachments.Document{Markdown: a.body, Dir: a.dir})
		indexes = append(indexes, i)
	}

	results, err := uploader.UploadAndAttachDocuments(context.Background(), docs, opts.Assets)

	// Without results, the files were refused before anything uploaded.
	if len(results) == 0 {
		if unreferenced, ok := errors.AsType[*attachments.UnreferencedError](err); ok {
			return unreferencedError(unreferenced.Paths)
		}
		return err
	}

	for j, r := range results {
		a := &artifacts[indexes[j]]
		a.body = r.Markdown
		a.attachErr = r.Err
		a.skip = r.Err != nil && len(r.Uploaded) == 0
	}
	return nil
}

// unreferencedError explains attached files that no document references,
// when there are several documents and none to append them to.
func unreferencedError(paths []string) error {
	if len(paths) == 1 {
		return fmt.Errorf("no file references %s; reference it in a file, or attach it when publishing a single artifact", paths[0])
	}
	list := paths[0] + " or " + paths[1]
	if len(paths) > 2 {
		list = strings.Join(paths[:len(paths)-1], ", ") + ", or " + paths[len(paths)-1]
	}
	return fmt.Errorf("no file references %s; reference them in a file, or attach them when publishing a single artifact", list)
}

// publishAction names an artifact in its failure line by what it was
// published from, or by its name when it came from --body.
func publishAction(a artifact) string {
	switch a.source.kind {
	case fromStdin:
		return "publish artifact from standard input"
	case fromBodyFlag:
		return fmt.Sprintf("publish artifact (%s)", text.RemoveExcessiveWhitespace(a.name))
	}
	return "publish artifact from " + a.source.arg
}
