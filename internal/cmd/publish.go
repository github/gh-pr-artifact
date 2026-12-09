package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewPublishCmd builds the publish command.
func NewPublishCmd(deps Dependencies) *cobra.Command {
	var repo, name, body, bodyFile, commit, artifactType string
	command := &cobra.Command{
		Use:   "publish {<pull-request-number> | <pull-request-url>} [<file>[#<name>]]...",
		Short: "Create or update pull request artifacts by name",
		Long: heredoc.Doc(`
			Publish one artifact for each file, creating it or updating it by name. If you
			already have an artifact with the name, its content is replaced by a new
			version; otherwise a new artifact is created. Other users' artifacts with the
			same name are never touched.

			A file becomes a document named after the file; add ` + "`#<name>`" + ` to choose a
			different name. A ` + "`.html`" + ` or ` + "`.htm`" + ` file becomes an HTML document.

			Artifact names can't contain some characters, such as parentheses. When a
			file's name has them, they're removed: ` + "`plan (1).md`" + ` is named ` + "`plan 1.md`" + `.

			Use ` + "`--body`" + ` to publish a single document from text, or ` + "`--body-file`" + ` to
			publish one artifact from a file (` + "`-`" + ` reads standard input). ` + "`--name`" + ` sets its name.

			Documents are saved as ` + "`generic`" + `, and HTML documents as ` + "`embedded_html`" + `. Use
			` + "`--type`" + ` to set the type of every document instead, whatever the file
			extension.

			An artifact's type can't change, so publishing a different type under an
			existing name fails. Each version is associated with the pull request's head
			commit unless ` + "`--commit`" + ` is set. An earlier version can be restored with
			` + "`edit --restore-version`" + `.
		`),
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
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVar(&name, "name", "", "Name for a single artifact")
	command.Flags().StringVarP(&body, "body", "b", "", "Content for a single document")
	command.Flags().StringVarP(&bodyFile, "body-file", "F", "", "Read content for a single artifact from `file` (use \"-\" to read from standard input)")
	command.Flags().StringVar(&commit, "commit", "", "Associate with a full commit `OID` (defaults to the PR head; an explicit empty value is unassociated)")
	command.Flags().StringVar(&artifactType, "type", "", "Type for documents: {generic|embedded_html}")
	attachFlag := attachments.AddFlag(command)
	command.RunE = func(command *cobra.Command, args []string) error {
		bodySet, fileSet, nameSet := command.Flags().Changed("body"), command.Flags().Changed("body-file"), command.Flags().Changed("name")
		files := args[1:]
		switch {
		case bodySet && fileSet:
			return errors.New("specify only one of `--body` or `--body-file`")
		case len(files) == 0 && !bodySet && !fileSet:
			return errors.New("specify a file, or use `--body` or `--body-file`")
		case len(files) > 0 && (bodySet || fileSet):
			return errors.New("specify files or one of `--body` and `--body-file`, not both")
		case nameSet && len(files) > 1:
			return errors.New("`--name` can only be used when creating one artifact")
		case (bodySet || bodyFile == "-") && !nameSet:
			return errors.New("`--name` is required with `--body` or `--body-file -`")
		}
		if nameSet {
			if err := validateName(name); err != nil {
				return err
			}
		}
		if artifactType != "" && !slices.Contains(api.ArtifactTypes, artifactType) {
			return fmt.Errorf("invalid argument %q for \"--type\" flag: valid values are {%s}", artifactType, strings.Join(api.ArtifactTypes, "|"))
		}
		if err := validateCommit(commit, false); err != nil {
			return err
		}

		var docs []document
		if bodySet || fileSet {
			doc, err := readDocument(body, bodyFile, fileSet, name, artifactType, deps)
			if err != nil {
				return err
			}
			docs = append(docs, doc)
		} else {
			for _, arg := range files {
				path, explicitName := attachments.SplitFileArg(arg)
				if path == "-" {
					return errors.New("cannot create an artifact from `-`; use `--body-file -` to read standard input")
				}
				if path != arg && explicitName == "" {
					return fmt.Errorf("artifact name after `#` cannot be blank in %q", arg)
				}
				if explicitName != "" && nameSet {
					return errors.New("specify the name with `#<name>` or `--name`, not both")
				}
				docName := name
				if explicitName != "" {
					if err := validateName(explicitName); err != nil {
						return err
					}
					docName = explicitName
				}
				doc, err := readDocument("", path, true, docName, artifactType, deps)
				if err != nil {
					return err
				}
				doc.Source = arg
				docs = append(docs, doc)
			}
		}
		names := make(map[string]bool)
		for _, doc := range docs {
			if names[doc.Name] {
				return fmt.Errorf("multiple documents use name %q; choose distinct names with #<name>", doc.Name)
			}
			names[doc.Name] = true
		}

		assets, err := attachFlag.UserAssets()
		if err != nil {
			return err
		}
		if len(assets) > 0 {
			var markdown []attachments.Document
			for _, doc := range docs {
				if supportsAttachments(doc.Type) {
					markdown = append(markdown, attachments.Document{Markdown: doc.Body, Dir: doc.BodyDir})
				}
			}
			if len(markdown) == 0 {
				return errors.New("`--attach` can't be used with HTML artifacts")
			}
			if err := attachments.ValidateDocuments(markdown, assets); err != nil {
				return err
			}
		}

		pull, err := target.Resolve(args[0], repo, deps.CurrentRepo)
		if err != nil {
			return err
		}
		if len(assets) > 0 && auth.IsEnterprise(pull.Repository.Host) {
			return errors.New("attaching files is not supported on GitHub Enterprise Server")
		}
		client, err := deps.ClientFactory(pull.Repository.Host)
		if err != nil {
			return err
		}
		resolved, err := client.ResolvePullRequest(command.Context(), pull.Repository, pull.Number)
		if err != nil {
			return err
		}
		if !command.Flags().Changed("commit") {
			commit = resolved.HeadOID
		}
		for i := range docs {
			docs[i].CommitOID = commit
		}
		return writeDocuments(command.Context(), deps, client, pull.Repository, resolved, docs, assets)
	}
	return command
}

func readDocument(body, path string, fromFile bool, name, typeFlag string, deps Dependencies) (document, error) {
	content, dir, source, err := readBody(body, path, fromFile, deps.In)
	if err != nil {
		return document{}, err
	}
	if name == "" && fromFile && path != "-" {
		name = fileArtifactName(path)
		if name == "" {
			return document{}, fmt.Errorf("cannot derive an artifact name from %s: the file name has no letters or numbers; name it with `#<name>` or `--name`", path)
		}
		if err := validateName(name); err != nil {
			return document{}, fmt.Errorf("cannot derive an artifact name from %s: %w; name it with `#<name>` or `--name`", path, err)
		}
	}
	artifactType := typeFlag
	if artifactType == "" {
		artifactType = api.ArtifactTypeGeneric
		if fromFile && isHTMLFile(path) {
			artifactType = api.ArtifactTypeEmbeddedHTML
		}
	}
	return document{Name: name, Body: content, BodyDir: dir, Source: source, Type: artifactType}, nil
}

func isHTMLFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return true
	}
	return false
}

// fileArtifactName keeps the characters a name allows, then trims anything
// that can't start or end a name.
func fileArtifactName(path string) string {
	name := strings.Map(func(r rune) rune {
		if isLetterOrNumber(r) || unicode.IsMark(r) || strings.ContainsRune(" ._-", r) {
			return r
		}
		return -1
	}, filepath.Base(path))
	name = strings.TrimLeftFunc(name, func(r rune) bool { return !isLetterOrNumber(r) })
	return strings.TrimRightFunc(name, func(r rune) bool { return !isLetterOrNumber(r) && !unicode.IsMark(r) })
}

func isLetterOrNumber(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}
