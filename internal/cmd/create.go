package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewCreateCmd builds the create command.
func NewCreateCmd(deps Dependencies) *cobra.Command {
	var repo, name, body, bodyFile, commit, artifactType string
	command := &cobra.Command{
		Use:     "create <pull-request-number-or-url> [<file>[#<name>]]...",
		Aliases: []string{"new"},
		Short:   "Create pull request artifacts",
		Long:    "Create generic Markdown artifacts or embedded HTML artifacts from files or a single --body/--body-file. Names are unique per creator. Use edit to update an existing artifact.",
		Args:    cobra.MinimumNArgs(1),
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVar(&name, "name", "", "Name for a single artifact")
	command.Flags().StringVarP(&body, "body", "b", "", "Content for a single Markdown document")
	command.Flags().StringVarP(&bodyFile, "body-file", "F", "", "Read a single document from `file` (use \"-\" for standard input)")
	command.Flags().StringVar(&commit, "commit", "", "Associate with a full commit `OID` (defaults to the PR head; an explicit empty value is unassociated)")
	command.Flags().StringVar(&artifactType, "type", api.ArtifactTypeGeneric, "Artifact type: `generic` or `embedded_html`")
	attachFlag := attachments.AddFlag(command)
	command.RunE = func(command *cobra.Command, args []string) error {
		bodySet, fileSet := command.Flags().Changed("body"), command.Flags().Changed("body-file")
		if bodySet && fileSet {
			return errors.New("specify only one of `--body` or `--body-file`")
		}
		if len(args) > 1 && (bodySet || fileSet) {
			return errors.New("positional files cannot be combined with `--body` or `--body-file`")
		}
		if len(args) == 1 && !bodySet && !fileSet {
			return errors.New("specify files, `--body`, or `--body-file`")
		}
		if len(args) > 2 && command.Flags().Changed("name") {
			return errors.New("`--name` requires a single artifact")
		}
		if command.Flags().Changed("name") {
			if err := validateName(name); err != nil {
				return err
			}
		}
		if artifactType != api.ArtifactTypeGeneric && artifactType != api.ArtifactTypeEmbeddedHTML {
			return fmt.Errorf("invalid artifact type %q: choose %q or %q", artifactType, api.ArtifactTypeGeneric, api.ArtifactTypeEmbeddedHTML)
		}
		if err := validateCommit(commit, false); err != nil {
			return err
		}
		var docs []document
		if bodySet || fileSet {
			doc, err := readDocument(body, bodyFile, fileSet, name, deps)
			if err != nil {
				return err
			}
			docs = append(docs, doc)
		} else {
			for _, arg := range args[1:] {
				path, explicitName, named := strings.Cut(arg, "#")
				if named && name != "" {
					return errors.New("specify a name with either `--name` or `#<name>`, not both")
				}
				docName := name
				if named {
					if err := validateName(explicitName); err != nil {
						return err
					}
					docName = explicitName
				}
				doc, err := readDocument("", path, true, docName, deps)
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
		if artifactType == api.ArtifactTypeEmbeddedHTML && len(assets) > 0 {
			return errors.New("attachments are not supported for embedded HTML artifacts")
		}
		if artifactType != api.ArtifactTypeEmbeddedHTML {
			if err := attachments.ValidateDocuments(attachmentDocuments(docs), assets); err != nil {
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
		owner, err := client.CurrentUser(command.Context())
		if err != nil {
			return err
		}
		existing, err := client.ListArtifacts(command.Context(), pull.Repository, pull.Number, api.ListOptions{CommitOID: "all"})
		if err != nil {
			return err
		}
		for _, artifact := range existing {
			if names[artifact.Name] && artifact.Creator != nil && artifact.Creator.ID == owner.ID {
				return fmt.Errorf("artifact %q already exists as number %d; use edit", artifact.Name, artifact.Number)
			}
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
			docs[i].Type = artifactType
		}
		return writeDocuments(command.Context(), deps, client, pull.Repository, resolved, docs, assets, "created")
	}
	return command
}

func readDocument(body, path string, fromFile bool, name string, deps Dependencies) (document, error) {
	content, dir, source, err := readBody(body, path, fromFile, deps.In)
	if err != nil {
		return document{}, err
	}
	if name == "" && fromFile && path != "-" {
		name = fileArtifactName(path)
	}
	if err := validateName(name); err != nil {
		return document{}, err
	}
	return document{Name: name, Body: content, BodyDir: dir, Source: source}, nil
}

func fileArtifactName(path string) string {
	var name strings.Builder
	for _, char := range filepath.Base(path) {
		if (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || strings.ContainsRune(" ._-", char) {
			name.WriteRune(char)
		}
	}
	return strings.Trim(name.String(), " ._-")
}
