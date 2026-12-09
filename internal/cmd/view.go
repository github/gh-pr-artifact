package cmd

import (
	"errors"
	"fmt"

	"github.com/MakeNowJust/heredoc"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewViewCmd builds the view command.
func NewViewCmd(deps Dependencies) *cobra.Command {
	var repo string
	var version int
	var web bool
	format := &output.JSONOptions{Available: output.ArtifactWithVersionsFields}
	command := &cobra.Command{
		Use:   "view {<pull-request> <artifact-number> | <artifact-url>}",
		Short: "View a pull request artifact",
		Long: heredoc.Docf(`
			Display a pull request artifact's name, type, commit, authors, content, and
			edit history.

			Name the artifact by its pull request and number, or by its URL. %[1]s<pull-request>%[1]s
			is a pull request number or URL.

			By default, the current version is shown. Use %[1]s--version%[1]s to show an earlier
			version from the edit history.

			With %[1]s--web%[1]s, open the artifact's page on GitHub.
		`, "`"),
		Example: heredoc.Doc(`
			# View artifact 7 on pull request 123
			$ gh pr-artifact view 123 7

			# View an earlier version
			$ gh pr-artifact view 123 7 --version 2

			# View an artifact by its URL
			$ gh pr-artifact view https://github.com/OWNER/REPO/pull/123/artifacts/7

			# Print an artifact's body
			$ gh pr-artifact view 123 7 --json body --jq .body
		`),
		Args: cobra.RangeArgs(1, 2),
		RunE: func(command *cobra.Command, args []string) error {
			jsonSet := command.Flags().Changed("json")
			versionSet := command.Flags().Changed("version")
			switch {
			case versionSet && jsonSet:
				return errors.New("specify only one of `--version` or `--json`")
			case versionSet && web:
				return errors.New("specify only one of `--version` or `--web`")
			case web && jsonSet:
				return errors.New("specify only one of `--web` or `--json`")
			case versionSet && version < 1:
				return fmt.Errorf("invalid version: %d", version)
			}
			if err := format.Validate(jsonSet, command.Flags().Changed("jq"), command.Flags().Changed("template")); err != nil {
				return err
			}
			pull, id, err := target.ResolveArtifact(args, repo, deps.CurrentRepo)
			if err != nil {
				return err
			}
			if id.Name != "" {
				return fmt.Errorf("invalid artifact number: %q; artifacts can only be viewed by number", id.Name)
			}
			number := id.Number
			client, err := deps.ClientFactory(pull.Repository.Host)
			if err != nil {
				return err
			}
			artifact, err := client.GetArtifact(command.Context(), pull.Repository, pull.Number, number)
			if err != nil {
				return err
			}
			viewing, err := findVersion(artifact, version)
			if err != nil {
				return err
			}
			p := commandPrinter(deps)
			if web {
				if deps.IsStdoutTTY != nil && deps.IsStdoutTTY() {
					fmt.Fprintf(deps.ErrOut, "Opening %s in your browser.\n", artifact.URL)
				}
				if deps.Browse == nil {
					return errors.New("opening a browser is unavailable")
				}
				return deps.Browse(artifact.URL)
			}
			if len(format.Fields) > 0 {
				return format.WriteArtifact(p, artifact)
			}
			return p.View(artifact, viewing, pull.Repository.Owner+"/"+pull.Repository.Name, pull.Number)
		},
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().IntVar(&version, "version", 0, "Show the version with this `number` from the edit history")
	command.Flags().BoolVarP(&web, "web", "w", false, "Open the artifact's page on GitHub")
	addJSONFlags(command, format)
	return command
}
