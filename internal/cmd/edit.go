package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewEditCmd builds the edit command.
func NewEditCmd(deps Dependencies) *cobra.Command {
	var repo, body, bodyFile, commit string
	var restoreVersion int
	command := &cobra.Command{
		Use:   "edit {<pull-request> <artifact-number-or-name> | <artifact-url>}",
		Short: "Edit a pull request artifact",
		Long: heredoc.Docf(`
			Replace a pull request artifact's content or change its commit association.
			Each edit saves a new version. The name and type never change.

			Name the artifact by its pull request and number, or by its URL. A number selects
			any artifact on the pull request. Instead of a number, you can give the name of
			one of your own artifacts. %[1]s<pull-request>%[1]s is a pull request number or URL.

			With only %[1]s--attach%[1]s, the attachments are appended to the current content.

			The commit association is kept unless %[1]s--commit%[1]s is set. The API can change an
			association but can't remove one.

			With %[1]s--restore-version%[1]s, an earlier version's content and commit association
			are saved as a new version. %[1]sgh pr-artifact view%[1]s shows the edit history.
		`, "`"),
		Example: heredoc.Doc(`
			# Replace a document's content with a file
			$ gh pr-artifact edit 123 7 --body-file test-report.md

			# Append an image to a document
			$ gh pr-artifact edit 123 7 --attach ./screenshots/after.png

			# Replace the content of your artifact named test-results
			$ gh pr-artifact edit 123 test-results --body-file test-results.md

			# Associate an artifact with another commit
			$ gh pr-artifact edit 123 7 --commit 6dcb09b5b57875f334f61aebed695e2e4193db5e

			# Restore an earlier version
			$ gh pr-artifact edit 123 7 --restore-version 2
		`),
		Args: cobra.RangeArgs(1, 2),
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVarP(&body, "body", "b", "", "New content")
	command.Flags().StringVarP(&bodyFile, "body-file", "F", "", "Read new content from `file` (use \"-\" to read from standard input)")
	command.Flags().StringVar(&commit, "commit", "", "Associate with a full commit `OID`")
	command.Flags().IntVar(&restoreVersion, "restore-version", 0, "Restore the version with this `number` from the edit history")
	attachFlag := attachments.AddFlag(command)
	command.RunE = func(command *cobra.Command, args []string) error {
		bodySet, fileSet := command.Flags().Changed("body"), command.Flags().Changed("body-file")
		commitSet, restoring := command.Flags().Changed("commit"), command.Flags().Changed("restore-version")
		editing := bodySet || fileSet || commitSet || attachFlag.Changed()
		switch {
		case restoring && editing:
			return errors.New("the `--restore-version` flag is not supported with `--body`, `--body-file`, `--attach`, or `--commit`")
		case bodySet && fileSet:
			return errors.New("specify only one of `--body` or `--body-file`")
		case restoring && restoreVersion < 1:
			return fmt.Errorf("invalid version: %d", restoreVersion)
		case !restoring && !editing:
			return errors.New("specify at least one of `--body`, `--body-file`, `--attach`, `--commit`, or `--restore-version`")
		case commitSet && commit == "":
			return errors.New("`--commit` cannot be blank; the API can't remove a commit association")
		}
		if err := validateCommit(commit, false); err != nil {
			return err
		}
		assets, err := attachFlag.UserAssets()
		if err != nil {
			return err
		}
		var content *string
		var dir, source string
		if bodySet || fileSet {
			value, bodyDir, bodySource, err := readBody(body, bodyFile, fileSet, deps.In)
			if err != nil {
				return err
			}
			content, dir, source = &value, bodyDir, bodySource
		}

		pull, id, err := target.ResolveArtifact(args, repo, deps.CurrentRepo)
		if err != nil {
			return err
		}
		if id.Name != "" {
			if err := validateName(id.Name); err != nil {
				return err
			}
		}
		if len(assets) > 0 && auth.IsEnterprise(pull.Repository.Host) {
			return errors.New("attaching files is not supported on GitHub Enterprise Server")
		}
		client, err := deps.ClientFactory(pull.Repository.Host)
		if err != nil {
			return err
		}

		ctx := command.Context()
		p := commandPrinter(deps)
		fullName := pull.Repository.Owner + "/" + pull.Repository.Name
		result := output.Result{Number: id.Number, Name: id.Name, Source: source}
		action := "update artifact " + id.Label()
		if restoring {
			action = "restore artifact " + id.Label()
		}
		// A name goes straight to the update unless the current artifact is
		// needed, since the API only gets artifacts by number.
		var current api.ArtifactWithVersions
		loaded := id.Name == "" || restoring || len(assets) > 0
		if loaded {
			number := id.Number
			if id.Name != "" {
				number, err = ownArtifactNumber(ctx, client, pull, id.Name)
				if err != nil {
					p.Failure(result, action, err)
					return ErrSilent
				}
			}
			current, err = client.GetArtifact(ctx, pull.Repository, pull.Number, number)
			if err != nil {
				p.Failure(result, action, err)
				return ErrSilent
			}
			result.Number, result.Name = current.Number, current.Name
		}

		var update api.ArtifactUpdate
		status, message := "updated", ""
		if restoring {
			version, err := findVersion(current, restoreVersion)
			if err != nil {
				return err
			}
			if version == nil || (version.Body == current.Body && (version.CommitOID == "" || version.CommitOID == current.CommitOID)) {
				p.Unchanged(result,
					fmt.Sprintf("Artifact %d (%s) on %s#%d already matches version %d", current.Number, cleanMessage(current.Name), fullName, pull.Number, restoreVersion),
					fmt.Sprintf("already matches version %d", restoreVersion))
				return nil
			}
			update.Body = &version.Body
			if version.CommitOID != "" && version.CommitOID != current.CommitOID {
				update.CommitOID = &version.CommitOID
			}
			status = "restored"
			message = fmt.Sprintf("Restored artifact %d (%s) to version %d on %s#%d", current.Number, cleanMessage(current.Name), restoreVersion, fullName, pull.Number)
		} else {
			if len(assets) > 0 && !supportsAttachments(current.Type) {
				return errors.New("`--attach` can't be used with HTML artifacts")
			}
			if content == nil && len(assets) > 0 {
				content = &current.Body
			}
			update.Body = content
			if commitSet {
				update.CommitOID = &commit
			}
		}

		var uploadErr error
		if len(assets) > 0 {
			if err := attachments.Validate(*update.Body, dir, assets); err != nil {
				return err
			}
			resolved, err := client.ResolvePullRequest(ctx, pull.Repository, pull.Number)
			if err != nil {
				return err
			}
			uploader := attachments.NewUploader(func(ctx context.Context, asset attachments.UserAsset) (string, error) {
				return client.UploadAttachment(ctx, pull.Repository, resolved, asset)
			})
			markdown, uploaded, err := uploader.UploadAndAttach(ctx, *update.Body, dir, assets)
			if err != nil && uploaded.Uploaded == 0 {
				p.Failure(result, action, err)
				return ErrSilent
			}
			update.Body, uploadErr = &markdown, err
		}

		updated, err := client.UpdateArtifact(ctx, pull.Repository, pull.Number, id.String(), update)
		if err != nil {
			p.Failure(result, action, errors.Join(uploadErr, err))
			return ErrSilent
		}
		if loaded && updated.Number != current.Number {
			uploadErr = errors.Join(uploadErr, fmt.Errorf("the server updated artifact %d instead of %d; the artifact may have changed concurrently", updated.Number, current.Number))
		}
		result.Number, result.Name = updated.Number, updated.Name
		if message == "" {
			message = output.Message(status, result, fullName, pull.Number)
		}
		if uploadErr != nil {
			p.Partial(status, result, message, uploadErr)
			return ErrSilent
		}
		p.Success(status, result, message)
		return nil
	}
	return command
}

// ownArtifactNumber finds the number of the authenticated user's artifact
// with the given name.
func ownArtifactNumber(ctx context.Context, client api.Client, pull target.Pull, name string) (int, error) {
	owner, err := client.CurrentUser(ctx)
	if err != nil {
		return 0, err
	}
	artifacts, err := client.ListArtifacts(ctx, pull.Repository, pull.Number, api.ListOptions{CommitOID: "all"})
	if err != nil {
		return 0, err
	}
	number := 0
	for _, artifact := range artifacts {
		if artifact.Name != name || artifact.Creator == nil || artifact.Creator.ID != owner.ID {
			continue
		}
		if number != 0 {
			return 0, fmt.Errorf("multiple artifacts match name %q and creator; use an artifact number", name)
		}
		number = artifact.Number
	}
	if number == 0 {
		return 0, fmt.Errorf("you have no artifact named %q", name)
	}
	return number, nil
}

// findVersion returns the numbered version from an artifact's edit history, or
// nil for the current version.
func findVersion(artifact api.ArtifactWithVersions, number int) (*api.Version, error) {
	if number == 0 {
		return nil, nil
	}
	for i, version := range artifact.Versions {
		if version.Version == number {
			if i == 0 {
				return nil, nil
			}
			return &artifact.Versions[i], nil
		}
	}
	return nil, fmt.Errorf("version %d not found for artifact %d", number, artifact.Number)
}
