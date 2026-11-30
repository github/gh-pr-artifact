package cmd

import (
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewViewCmd builds the view command.
func NewViewCmd(deps Dependencies) *cobra.Command {
	var repo string
	commit := "all"
	format := &output.JSONOptions{}
	command := &cobra.Command{
		Use:   "view <pull-request-number-or-url> <artifact-number>",
		Short: "View a Markdown pull request artifact",
		Long:  "Display an artifact's name, creator, commit, timestamps, and Markdown body. By default, show its newest retained version regardless of commit.",
		Args:  cobra.ExactArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			number, err := artifactNumber(args[1])
			if err != nil {
				return err
			}
			if err := format.Validate(command.Flags().Changed("json"), command.Flags().Changed("jq"), command.Flags().Changed("template")); err != nil {
				return err
			}
			if err := validateCommit(commit, true); err != nil {
				return err
			}
			pull, err := target.Resolve(args[0], repo, deps.CurrentRepo)
			if err != nil {
				return err
			}
			client, err := deps.ClientFactory(pull.Repository.Host)
			if err != nil {
				return err
			}
			var artifact api.Artifact
			if commit == "all" {
				artifact, err = client.GetArtifact(command.Context(), pull.Repository, pull.Number, number)
			} else {
				var artifacts []api.Artifact
				artifacts, err = client.ListArtifacts(command.Context(), pull.Repository, pull.Number, api.ListOptions{CommitOID: commit})
				if err == nil {
					artifact, err = findArtifact(artifacts, number)
				}
			}
			if err != nil {
				return err
			}
			p := commandPrinter(deps)
			if len(format.Fields) > 0 {
				return format.Write(p, []api.Artifact{artifact}, true)
			}
			return p.View(artifact, pull.Repository.Owner+"/"+pull.Repository.Name, pull.Number)
		},
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVar(&commit, "commit", "all", "Select versions for a full commit `OID`, current, or all")
	addJSONFlags(command, format)
	return command
}
