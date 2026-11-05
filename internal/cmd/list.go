package cmd

import (
	"context"
	"fmt"

	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

// ListOptions holds flags and dependencies for list.
type ListOptions struct {
	Deps      Dependencies
	TargetArg string
	Repo      string
}

// NewListCmd builds the list command.
func NewListCmd(deps Dependencies, runF func(context.Context, *ListOptions) error) *cobra.Command {
	options := &ListOptions{Deps: deps}
	command := &cobra.Command{
		Use:   "list <pull-request-number-or-url>",
		Short: "List pull request artifacts",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			options.TargetArg = args[0]
			if runF != nil {
				return runF(command.Context(), options)
			}
			return listRun(command.Context(), options)
		},
	}
	command.Flags().StringVarP(&options.Repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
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
	artifacts, err := client.ListArtifacts(ctx, pull.Repository, pull.Number)
	if err != nil {
		return fmt.Errorf("failed to list artifacts: %w", err)
	}
	return (output.Printer{
		Out:         options.Deps.Out,
		ErrOut:      options.Deps.ErrOut,
		IsStdoutTTY: options.Deps.IsStdoutTTY,
	}).List(artifacts)
}
