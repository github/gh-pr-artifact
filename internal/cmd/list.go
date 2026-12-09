package cmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/MakeNowJust/heredoc"

	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// ListOptions holds flags and dependencies for list.
type ListOptions struct {
	Deps      Dependencies
	TargetArg string
	Repo      string
	CommitOID string
	Type      string
	Limit     int
	Format    output.JSONOptions
}

// NewListCmd builds the list command.
func NewListCmd(deps Dependencies, runF func(context.Context, *ListOptions) error) *cobra.Command {
	options := &ListOptions{Deps: deps}
	command := &cobra.Command{
		Use:   "list {<pull-request-number> | <pull-request-url>}",
		Short: "List artifacts on a pull request",
		Long: heredoc.Docf(`
			List the artifacts on a pull request, in number order. Every artifact is listed
			unless you set %[1]s--limit%[1]s.

			By default, each artifact's version for the pull request's head commit is
			listed, falling back to its newest unassociated version. %[1]s--commit%[1]s selects
			versions for another commit, or %[1]sall%[1]s lists each artifact's newest version
			regardless of commit.
		`, "`"),
		Example: heredoc.Doc(`
			# List the artifacts on pull request 123
			$ gh pr-artifact list 123

			# List every artifact, whatever its commit
			$ gh pr-artifact list 123 --commit all

			# List only HTML documents
			$ gh pr-artifact list 123 --type embedded_html

			# Print artifact numbers and names as JSON
			$ gh pr-artifact list 123 --json number,name
		`),
		Aliases: []string{"ls"},
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			options.TargetArg = args[0]
			if command.Flags().Changed("limit") && options.Limit < 1 {
				return fmt.Errorf("invalid limit: %d", options.Limit)
			}
			if options.Type != "" && !slices.Contains(api.ArtifactTypes, options.Type) {
				return fmt.Errorf("invalid argument %q for \"--type\" flag: valid values are {%s}", options.Type, strings.Join(api.ArtifactTypes, "|"))
			}
			if err := validateCommit(options.CommitOID, true); err != nil {
				return err
			}
			if err := options.Format.Validate(command.Flags().Changed("json"), command.Flags().Changed("jq"), command.Flags().Changed("template")); err != nil {
				return err
			}
			if runF != nil {
				return runF(command.Context(), options)
			}
			return listRun(command.Context(), options)
		},
	}
	command.Flags().StringVarP(&options.Repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVar(&options.CommitOID, "commit", "", "Select versions for a full commit `OID`, current, or all (defaults to current)")
	command.Flags().StringVar(&options.Type, "type", "", "Filter by type: {generic|embedded_html}")
	command.Flags().IntVarP(&options.Limit, "limit", "L", 0, "Maximum number of artifacts to fetch")
	addJSONFlags(command, &options.Format)
	return command
}

func listRun(ctx context.Context, options *ListOptions) error {
	pull, err := target.Resolve(options.TargetArg, options.Repo, options.Deps.CurrentRepo)
	if err != nil {
		return err
	}
	client, err := options.Deps.ClientFactory(pull.Repository.Host)
	if err != nil {
		return fmt.Errorf("failed to list artifacts: %w", err)
	}
	// The API can't filter by type, so a type filter lists everything before
	// applying the limit.
	limit := options.Limit
	if options.Type != "" {
		limit = 0
	}
	artifacts, err := client.ListArtifacts(ctx, pull.Repository, pull.Number, api.ListOptions{CommitOID: options.CommitOID, Limit: limit})
	if err != nil {
		return fmt.Errorf("failed to list artifacts: %w", err)
	}
	if options.Type != "" {
		artifacts = slices.DeleteFunc(artifacts, func(a api.Artifact) bool { return a.Type != options.Type })
		if options.Limit > 0 && len(artifacts) > options.Limit {
			artifacts = artifacts[:options.Limit]
		}
	}
	p := commandPrinter(options.Deps)
	if len(options.Format.Fields) > 0 {
		return options.Format.WriteList(p, artifacts)
	}
	return p.List(artifacts, pull.Repository.Owner+"/"+pull.Repository.Name, pull.Number, options.Type != "")
}
