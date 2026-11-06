package cmd

import (
	"errors"
	"fmt"
	"strings"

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
		Use:   "delete <pull-request-number-or-url> <artifact-number>...",
		Short: "Delete your own pull request artifacts",
		Long:  "Delete artifacts by number. Deletion cannot be undone. Confirmation is required in a terminal; --yes is required when prompting is unavailable.",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			numbers := []int{}
			seen := map[int]bool{}
			for _, arg := range args[1:] {
				number, err := artifactNumber(arg)
				if err != nil {
					return err
				}
				if !seen[number] {
					numbers = append(numbers, number)
					seen[number] = true
				}
			}
			if !yes && (deps.CanPrompt == nil || !deps.CanPrompt()) {
				return errors.New("--yes required when not running interactively")
			}
			pull, err := target.Resolve(args[0], repo, deps.CurrentRepo)
			if err != nil {
				return err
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
			type lookup struct {
				artifact api.Artifact
				err      error
			}
			lookups := make([]lookup, len(numbers))
			failed := false
			p := commandPrinter(deps)
			printFailure := func(number int, err error) {
				if deps.IsStdoutTTY != nil && deps.IsStdoutTTY() {
					p.Failure(output.Result{Number: number}, fmt.Sprintf("delete artifact %d", number), err)
				} else {
					fmt.Fprintf(deps.ErrOut, "%d: %s\n", number, cleanMessage(err.Error()))
				}
			}
			for i, number := range numbers {
				lookups[i].artifact, lookups[i].err = ownedArtifact(artifacts, number, owner)
				if lookups[i].err != nil {
					failed = true
				}
			}
			ref := fmt.Sprintf("%s/%s#%d", pull.Repository.Owner, pull.Repository.Name, pull.Number)
			if !yes {
				if failed {
					for i, l := range lookups {
						if l.err != nil {
							printFailure(numbers[i], l.err)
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
					labels[i] = fmt.Sprintf("%d (%s)", l.artifact.Number, cleanMessage(l.artifact.Name))
				}
				fmt.Fprintln(deps.Out, "! Deleted artifacts cannot be recovered.")
				confirmed, err := deps.Confirm(fmt.Sprintf("Delete artifacts %s from %s?", strings.Join(labels, ", "), ref), false)
				if err != nil {
					return err
				}
				if !confirmed {
					return errors.New("deletion cancelled")
				}
			}
			for i, l := range lookups {
				if l.err != nil {
					printFailure(numbers[i], l.err)
					continue
				}
				if err := client.DeleteArtifact(command.Context(), pull.Repository, pull.Number, l.artifact.Name); err != nil {
					printFailure(numbers[i], err)
					failed = true
					continue
				}
				if deps.IsStdoutTTY != nil && deps.IsStdoutTTY() {
					fmt.Fprintf(deps.ErrOut, "✓ Deleted artifact %d (%s) from %s\n", l.artifact.Number, cleanMessage(l.artifact.Name), ref)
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
