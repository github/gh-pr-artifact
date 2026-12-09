package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/MakeNowJust/heredoc"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// NewDeleteCmd builds the delete command.
func NewDeleteCmd(deps Dependencies) *cobra.Command {
	var repo string
	var yes bool
	command := &cobra.Command{
		Use:   "delete {<pull-request> <artifact-number-or-name>... | <artifact-url>...}",
		Short: "Delete pull request artifacts",
		Long: heredoc.Docf(`
			Delete artifacts from a pull request. A deleted artifact can't be restored.

			Name artifacts by their pull request and numbers, or by their URLs, which must
			all be on one pull request. A number selects any artifact on the pull request.
			Instead of a number, you can give the name of one of your own artifacts.
			%[1]s<pull-request>%[1]s is a pull request number or URL.

			In a terminal, deletion requires confirmation. %[1]s--yes%[1]s skips the prompt and is
			required when prompting is unavailable.
		`, "`"),
		Example: heredoc.Doc(`
			# Delete artifact 7 from pull request 123
			$ gh pr-artifact delete 123 7

			# Delete two artifacts without a prompt
			$ gh pr-artifact delete 123 7 8 --yes

			# Delete your artifact named test-results
			$ gh pr-artifact delete 123 test-results --yes
		`),
		Args: cobra.MinimumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			pull, ids, err := target.ResolveArtifacts(args, repo, deps.CurrentRepo)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if id.Name != "" {
					if err := validateName(id.Name); err != nil {
						return err
					}
				}
			}
			if !yes && (deps.CanPrompt == nil || !deps.CanPrompt()) {
				return errors.New("--yes required when not running interactively")
			}
			client, err := deps.ClientFactory(pull.Repository.Host)
			if err != nil {
				return err
			}

			// Numbers are looked up first so the prompt and messages can name each
			// artifact. A name selects the caller's own artifact, which the server
			// resolves when deleting.
			type lookup struct {
				id    target.Identifier
				label string
				err   error
			}
			lookups := make([]lookup, len(ids))
			var artifacts []api.Artifact
			for _, id := range ids {
				if id.Name == "" {
					artifacts, err = client.ListArtifacts(command.Context(), pull.Repository, pull.Number, api.ListOptions{CommitOID: "all"})
					if err != nil {
						return err
					}
					break
				}
			}
			failed := false
			for i, id := range ids {
				lookups[i].id, lookups[i].label = id, id.Label()
				if id.Name != "" {
					continue
				}
				artifact, err := findArtifact(artifacts, id.Number)
				if err != nil {
					lookups[i].err = err
					failed = true
					continue
				}
				lookups[i].label = fmt.Sprintf("%d (%s)", artifact.Number, cleanMessage(artifact.Name))
			}

			p := commandPrinter(deps)
			printFailure := func(id target.Identifier, err error) {
				if deps.IsStdoutTTY != nil && deps.IsStdoutTTY() {
					p.Failure(output.Result{Number: id.Number, Name: id.Name}, "delete artifact "+id.Label(), err)
				} else {
					fmt.Fprintf(deps.ErrOut, "%s: %s\n", cleanMessage(id.String()), cleanMessage(err.Error()))
				}
			}
			ref := fmt.Sprintf("%s/%s#%d", pull.Repository.Owner, pull.Repository.Name, pull.Number)
			if !yes {
				if failed {
					for _, l := range lookups {
						if l.err != nil {
							printFailure(l.id, l.err)
						}
					}
					fmt.Fprintln(deps.ErrOut, "No artifacts were deleted.")
					return ErrSilent
				}
				if deps.Confirm == nil {
					return errors.New("interactive confirmation is unavailable; pass --yes to confirm deletion")
				}
				labels := make([]string, len(lookups))
				for i, l := range lookups {
					labels[i] = l.label
				}
				noun := "artifact"
				if len(labels) > 1 {
					noun = "artifacts"
				}
				fmt.Fprintln(deps.Out, "! Deleted artifacts cannot be recovered.")
				confirmed, err := deps.Confirm(fmt.Sprintf("Delete %s %s from %s?", noun, joinList(labels), ref), false)
				if err != nil {
					return err
				}
				if !confirmed {
					return errors.New("deletion cancelled")
				}
			}
			for _, l := range lookups {
				if l.err != nil {
					printFailure(l.id, l.err)
					continue
				}
				if err := client.DeleteArtifact(command.Context(), pull.Repository, pull.Number, l.id.String()); err != nil {
					printFailure(l.id, err)
					failed = true
					continue
				}
				if deps.IsStdoutTTY != nil && deps.IsStdoutTTY() {
					fmt.Fprintf(deps.ErrOut, "✓ Deleted artifact %s from %s\n", l.label, ref)
				}
			}
			if failed {
				return ErrSilent
			}
			return nil
		},
	}
	command.Flags().StringVarP(&repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().BoolVar(&yes, "yes", false, "Confirm deletion without prompting")
	return command
}

func cleanMessage(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// joinList joins items as "a", "a and b", or "a, b, and c".
func joinList(items []string) string {
	switch len(items) {
	case 0, 1:
		return strings.Join(items, "")
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}
