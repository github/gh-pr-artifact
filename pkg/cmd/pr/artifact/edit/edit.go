package edit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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

// EditOptions holds the flags and dependencies of gh pr-artifact edit.
type EditOptions struct {
	IO         *iostreams.IOStreams
	HttpClient func() (*http.Client, error)
	BaseRepo   func() (ghrepo.Interface, error)
	Client     func() (client.ArtifactClient, error)

	PullNumber int
	Artifact   shared.Identifier
	// Body is the new content from --body, or nil when --body wasn't given.
	Body *string
	// BodyFile is the file --body-file reads the new content from, "-" for
	// standard input, or empty when --body-file wasn't given. Result lines
	// show it as the source.
	BodyFile string
	// CommitOID is the commit from --commit to associate the new version
	// with, or nil to keep the current association.
	CommitOID *string
	// RestoreVersion is the version from the edit history to restore with
	// --restore-version, or 0 when it wasn't given. A restore takes its body
	// and commit from that version, so no other flag goes with it.
	RestoreVersion int

	AttachFlag *attachments.Flag
	Assets     []attachments.UserAsset
}

// NewCmdEdit creates the gh pr-artifact edit command.
func NewCmdEdit(f *factory.Factory, runF func(*EditOptions) error) *cobra.Command {
	opts := &EditOptions{
		IO:         f.IOStreams,
		HttpClient: f.HttpClient,
	}

	cmd := &cobra.Command{
		Use:   "edit {<pull-request> <artifact-number-or-name> | <artifact-url>}",
		Short: "Edit a pull request artifact (preview)",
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
		Args: cmdutil.RangeArgs(1, 2, shared.MissingArtifactMessage),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			opts.PullNumber, opts.BaseRepo, opts.Artifact, err = shared.ParseArtifactArg(args, f.BaseRepo, true)
			if err != nil {
				return cmdutil.FlagErrorWrap(err)
			}

			// An empty --body-file names no file, as in gh issue edit.
			editing := opts.Body != nil || opts.BodyFile != "" || opts.CommitOID != nil || opts.AttachFlag.Changed()
			restoring := cmd.Flags().Changed("restore-version")
			if restoring && editing {
				return cmdutil.FlagErrorf("the `--restore-version` flag is not supported with `--body`, `--body-file`, `--attach`, or `--commit`")
			}
			if err := cmdutil.MutuallyExclusive("specify only one of `--body` or `--body-file`", opts.Body != nil, opts.BodyFile != ""); err != nil {
				return err
			}
			switch {
			case restoring && opts.RestoreVersion < 1:
				return cmdutil.FlagErrorf("invalid version: %v", opts.RestoreVersion)
			case !restoring && !editing:
				return cmdutil.FlagErrorf("specify at least one of `--body`, `--body-file`, `--attach`, `--commit`, or `--restore-version`")
			case opts.Body != nil && strings.TrimSpace(*opts.Body) == "":
				return cmdutil.FlagErrorf("`--body` cannot be blank")
			case opts.Body != nil && !shared.IsText(*opts.Body):
				return cmdutil.FlagErrorf("`--body` is not valid UTF-8 text")
			case opts.CommitOID != nil && *opts.CommitOID == "":
				return cmdutil.FlagErrorf("`--commit` cannot be blank; the API can't remove a commit association")
			}
			if opts.CommitOID != nil {
				if err := shared.ValidateCommit(*opts.CommitOID, false); err != nil {
					return err
				}
			}

			opts.Assets, err = opts.AttachFlag.UserAssets()
			if err != nil {
				return err
			}
			opts.Client = shared.ClientFunc(f)

			if runF != nil {
				return runF(opts)
			}
			return editRun(opts)
		},
	}

	cmdutil.NilStringFlag(cmd, &opts.Body, "body", "b", "New content")
	cmd.Flags().StringVarP(&opts.BodyFile, "body-file", "F", "", "Read new content from `file` (use \"-\" to read from standard input)")
	cmdutil.NilStringFlag(cmd, &opts.CommitOID, "commit", "", "Associate with a full commit `OID`")
	opts.AttachFlag = attachments.AddFlag(cmd)
	cmd.Flags().IntVar(&opts.RestoreVersion, "restore-version", 0, "Restore the version with this `number` from the edit history")

	return cmd
}

func editRun(opts *EditOptions) error {
	repo, err := opts.BaseRepo()
	if err != nil {
		return err
	}

	// The new content is read and checked before any request, so a file that
	// can't be used fails without one.
	content, dir, err := readContent(opts)
	if err != nil {
		return err
	}

	c, err := opts.Client()
	if err != nil {
		return err
	}

	id := opts.Artifact
	action := "update artifact " + id.Label()
	if opts.RestoreVersion > 0 {
		action = "restore artifact " + id.Label()
	}
	result := shared.Result{Number: id.Number, Name: text.RemoveExcessiveWhitespace(id.Name), Source: opts.BodyFile}

	// A name goes straight to the update, which the server resolves to the
	// caller's own artifact, unless the current artifact is needed. The API
	// only gets artifacts by number, so a name is looked up first then.
	if id.Name != "" && opts.RestoreVersion == 0 && len(opts.Assets) == 0 {
		updated, err := c.Update(repo, opts.PullNumber, id.String(), content, opts.CommitOID)
		if err != nil {
			shared.PrintFailure(opts.IO, result, action, err)
			return cmdutil.SilentError
		}
		return printUpdated(opts, repo, result, updated, nil)
	}

	number := id.Number
	if id.Name != "" {
		number, err = ownArtifactNumber(c, repo, opts.PullNumber, id.Name)
		if err != nil {
			shared.PrintFailure(opts.IO, result, action, err)
			return cmdutil.SilentError
		}
	}
	current, err := c.Get(repo, opts.PullNumber, number)
	if err != nil {
		shared.PrintFailure(opts.IO, result, action, err)
		return cmdutil.SilentError
	}
	result.Number = current.Number
	result.Name = text.RemoveExcessiveWhitespace(current.Name)

	// The type decides what the new content can be, so every check that
	// depends on it runs before anything is uploaded or saved.
	if err := shared.CheckType(current.Artifact); err != nil {
		return err
	}
	if opts.RestoreVersion > 0 {
		return restoreVersion(opts, c, repo, current, result, action)
	}
	body, uploadErr, err := attach(opts, c, repo, current.Artifact, content, dir)
	if err != nil {
		return err
	}
	if uploadErr != nil && body == nil {
		shared.PrintFailure(opts.IO, result, action, uploadErr)
		return cmdutil.SilentError
	}

	updated, err := c.Update(repo, opts.PullNumber, strconv.Itoa(current.Number), body, opts.CommitOID)
	if err != nil {
		shared.PrintFailure(opts.IO, result, action, err)
		return cmdutil.SilentError
	}
	return printUpdated(opts, repo, result, updated, uploadErr)
}

// attach uploads the --attach files and returns the body to save, with its
// references pointing at them, or content unchanged without --attach. With
// only --attach, the files are appended to the current body. Uploads can't be
// undone, so the body is returned if any file uploaded, with uploadErr set
// when another failed. When none did, the body is nil and uploadErr says why.
func attach(opts *EditOptions, c client.ArtifactClient, repo ghrepo.Interface, current client.Artifact, content *string, dir string) (body *string, uploadErr error, err error) {
	if len(opts.Assets) == 0 {
		return content, nil, nil
	}
	if !shared.SupportsAttachments(current.Type) {
		return nil, nil, errors.New("`--attach` can't be used with HTML artifacts")
	}
	if content == nil {
		content = &current.Body
	}

	pull, err := c.PullRequest(repo, opts.PullNumber)
	if err != nil {
		return nil, nil, err
	}
	uploader, err := shared.NewUploader(opts.HttpClient, repo, pull)
	if err != nil {
		return nil, nil, err
	}
	// A --body-file's references resolve against its own directory first.
	// Other content has no directory of its own, so its references resolve
	// against the working directory.
	md, uploadResult, uploadErr := uploader.UploadAndAttach(context.Background(), *content, dir, opts.Assets)
	if uploadErr != nil && uploadResult.Uploaded == 0 {
		return nil, uploadErr, nil
	}
	return &md, uploadErr, nil
}

// printUpdated prints the result line of a saved edit, which is a partial
// failure when some --attach files didn't upload.
func printUpdated(opts *EditOptions, repo ghrepo.Interface, result shared.Result, updated *client.Artifact, uploadErr error) error {
	result.Number = updated.Number
	result.Name = text.RemoveExcessiveWhitespace(updated.Name)
	message := fmt.Sprintf("Updated artifact %d (%s) on %s#%d", updated.Number, result.Name, ghrepo.FullName(repo), opts.PullNumber)
	if uploadErr != nil {
		shared.PrintPartialFailure(opts.IO, "updated", result, message, uploadErr)
		return cmdutil.SilentError
	}
	shared.PrintSuccess(opts.IO, "updated", result, opts.IO.ColorScheme().SuccessIcon(), message)
	return nil
}

// restoreVersion saves the body of version opts.RestoreVersion, and its
// commit association when it has one, as a new version. They are sent as the
// API returned them, so the server checks them like any other edit. Every
// save adds a version to the edit history, even when nothing changed, so
// nothing is saved when the artifact already matches the version.
func restoreVersion(opts *EditOptions, c client.ArtifactClient, repo ghrepo.Interface, current *client.ArtifactWithVersions, result shared.Result, action string) error {
	v, err := shared.FindVersion(current, opts.RestoreVersion)
	if err != nil {
		return err
	}
	// FindVersion returns nil for the current version, which the artifact
	// matches. The API can't remove a commit association, so a version
	// without one matches on its body alone.
	if v == nil || (v.Body == current.Body && (v.CommitOID == "" || v.CommitOID == current.CommitOID)) {
		message := fmt.Sprintf("Artifact %d (%s) on %s#%d already matches version %d", current.Number, result.Name, ghrepo.FullName(repo), opts.PullNumber, opts.RestoreVersion)
		shared.PrintUnchanged(opts.IO, result, message, fmt.Sprintf("already matches version %d", opts.RestoreVersion))
		return nil
	}

	var commitOID *string
	if v.CommitOID != "" && v.CommitOID != current.CommitOID {
		commitOID = &v.CommitOID
	}
	updated, err := c.Update(repo, opts.PullNumber, strconv.Itoa(current.Number), &v.Body, commitOID)
	if err != nil {
		shared.PrintFailure(opts.IO, result, action, err)
		return cmdutil.SilentError
	}

	result.Name = text.RemoveExcessiveWhitespace(updated.Name)
	message := fmt.Sprintf("Restored artifact %d (%s) to version %d on %s#%d", current.Number, result.Name, opts.RestoreVersion, ghrepo.FullName(repo), opts.PullNumber)
	shared.PrintSuccess(opts.IO, "restored", result, opts.IO.ColorScheme().SuccessIcon(), message)
	return nil
}

// ownArtifactNumber finds the number of the authenticated user's artifact
// with the given name.
func ownArtifactNumber(c client.ArtifactClient, repo ghrepo.Interface, pullNumber int, name string) (int, error) {
	owner, err := c.CurrentUser(repo)
	if err != nil {
		return 0, fmt.Errorf("could not identify the authenticated artifact owner: %w", err)
	}
	artifacts, err := c.List(repo, pullNumber, "all", 0)
	if err != nil {
		return 0, err
	}
	number := 0
	for _, a := range artifacts {
		if a.Name != name || a.Creator == nil || a.Creator.ID != owner.ID {
			continue
		}
		if number != 0 {
			return 0, fmt.Errorf("multiple artifacts match name %q and creator; use an artifact number", name)
		}
		number = a.Number
	}
	if number == 0 {
		return 0, fmt.Errorf("you have no artifact named %q", name)
	}
	return number, nil
}

// readContent returns the new content from --body or --body-file, or nil
// when neither was given, and the directory a --body-file's references
// resolve against, which is empty for any other content. Standard input is
// only read with --body-file -, so a stdin that never closes can't hang the
// command.
func readContent(opts *EditOptions) (*string, string, error) {
	if opts.BodyFile == "" {
		return opts.Body, "", nil
	}
	content, dir, err := shared.ReadContent(opts.BodyFile, opts.IO.In)
	if err != nil {
		source := opts.BodyFile
		if source == "-" {
			source = "standard input"
		}
		return nil, "", fmt.Errorf("failed to read new content for artifact %s from %s: %w", opts.Artifact.Label(), source, err)
	}
	return &content, dir, nil
}
