package cmd

import (
	"context"
	"fmt"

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
	Limit     int
	Format    output.JSONOptions
}

// NewListCmd builds the list command.
func NewListCmd(deps Dependencies, runF func(context.Context, *ListOptions) error) *cobra.Command {
	options := &ListOptions{Deps: deps}
	command := &cobra.Command{
		Use:     "list <pull-request-number-or-url>",
		Short:   "List pull request artifacts",
		Aliases: []string{"ls"},
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			options.TargetArg = args[0]
			if command.Flags().Changed("limit") && options.Limit < 1 {
				return fmt.Errorf("invalid limit: %d", options.Limit)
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
	artifacts, err := client.ListArtifacts(ctx, pull.Repository, pull.Number, api.ListOptions{CommitOID: options.CommitOID, Limit: options.Limit})
	if err != nil {
		return fmt.Errorf("failed to list artifacts: %w", err)
	}
	p := commandPrinter(options.Deps)
	if len(options.Format.Fields) > 0 {
		return options.Format.Write(p, artifacts, false)
	}
	return p.List(artifacts, pull.Repository.Owner+"/"+pull.Repository.Name, pull.Number)
}
