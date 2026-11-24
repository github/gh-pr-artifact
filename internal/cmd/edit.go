package cmd

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewEditCmd builds the edit command.
func NewEditCmd(deps Dependencies) *cobra.Command {
	var repo, body, bodyFile, commit string
	command := &cobra.Command{
		Use:   "edit <pull-request-number-or-url> <artifact-number>",
		Short: "Replace an artifact's content or append attachments",
		Long:  "Edit one of your own artifacts by number. With only --attach, append attachments to its existing Markdown body. The name and type cannot change. The existing commit association is kept unless --commit is supplied.",
		Args:  cobra.ExactArgs(2),
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVarP(&body, "body", "b", "", "Complete replacement Markdown body")
	command.Flags().StringVarP(&bodyFile, "body-file", "F", "", "Read replacement Markdown from `file` (use \"-\" for standard input)")
	command.Flags().StringVar(&commit, "commit", "", "Change the associated commit to a full `OID` (empty removes the association)")
	attachFlag := attachments.AddFlag(command)
	command.RunE = func(command *cobra.Command, args []string) error {
		number, err := artifactNumber(args[1])
		if err != nil {
			return err
		}
		bodySet, fileSet := command.Flags().Changed("body"), command.Flags().Changed("body-file")
		if bodySet && fileSet {
			return errors.New("specify only one of `--body` or `--body-file`")
		}
		assets, err := attachFlag.UserAssets()
		if err != nil {
			return err
		}
		if !bodySet && !fileSet && len(assets) == 0 && !command.Flags().Changed("commit") {
			return errors.New("specify `--body`, `--body-file`, `--attach`, or `--commit`")
		}
		if err := validateCommit(commit, false); err != nil {
			return err
		}
		doc := document{Number: number}
		if bodySet || fileSet {
			doc.Body, doc.BodyDir, doc.Source, err = readBody(body, bodyFile, fileSet, deps.In)
			if err != nil {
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
		artifacts, err := client.ListArtifacts(command.Context(), pull.Repository, pull.Number, api.ListOptions{CommitOID: "all"})
		if err != nil {
			return err
		}
		existing, err := ownedArtifact(artifacts, number, owner)
		if err != nil {
			return err
		}
		doc.Name, doc.CommitOID, doc.Type = existing.Name, existing.CommitOID, existing.Type
		if doc.Type == "" {
			doc.Type = api.ArtifactTypeGeneric
		}
		if doc.Type == api.ArtifactTypeEmbeddedHTML && len(assets) > 0 {
			return errors.New("attachments are not supported for embedded HTML artifacts")
		}
		if !bodySet && !fileSet {
			doc.Body = existing.Body
		}
		if command.Flags().Changed("commit") {
			doc.CommitOID = commit
		}
		if doc.Type != api.ArtifactTypeEmbeddedHTML {
			if err := attachments.Validate(doc.Body, doc.BodyDir, assets); err != nil {
				return err
			}
		}
		resolved, err := client.ResolvePullRequest(command.Context(), pull.Repository, pull.Number)
		if err != nil {
			return err
		}
		return writeDocuments(command.Context(), deps, client, pull.Repository, resolved, []document{doc}, assets, "updated")
	}
	return command
}

func artifactNumber(value string) (int, error) {
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("invalid artifact number: %q", value)
	}
	return number, nil
}
