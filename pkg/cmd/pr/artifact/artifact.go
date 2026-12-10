// Package artifact holds gh pr-artifact, the command group for the Markdown
// and HTML documents attached to a pull request.
package artifact

import (
	"github.com/MakeNowJust/heredoc"
	"github.com/github/gh-pr-artifact/internal/factory"
	cmdDelete "github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/delete"
	cmdEdit "github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/edit"
	cmdList "github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/list"
	cmdPublish "github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/publish"
	cmdView "github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/view"
	"github.com/spf13/cobra"
)

// NewCmdArtifact returns the gh pr-artifact command group, which is in
// preview.
func NewCmdArtifact(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "artifact <command>",
		Short: "Work with pull request artifacts (preview)",
		Long: heredoc.Docf(`
			Working with pull request artifacts in the GitHub CLI is in preview and subject to change without notice.

			Pull request artifacts are Markdown and HTML documents attached to a pull request.
			They are not GitHub Actions artifacts; to download those, use %[1]sgh run download%[1]s.
		`, "`"),
	}

	cmd.AddCommand(cmdList.NewCmdList(f, nil))
	cmd.AddCommand(cmdView.NewCmdView(f, nil))
	cmd.AddCommand(cmdPublish.NewCmdPublish(f, nil))
	cmd.AddCommand(cmdEdit.NewCmdEdit(f, nil))
	cmd.AddCommand(cmdDelete.NewCmdDelete(f, nil))

	return cmd
}
