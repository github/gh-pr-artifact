package cmd

import (
	"io"
	"os"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/cli/go-gh/v2/pkg/term"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/spf13/cobra"
)

// ErrSilent signals that command output already described the failure.
var ErrSilent = silentError{}

type silentError struct{}

func (silentError) Error() string { return "command failed" }

// Dependencies are injectable command dependencies.
type Dependencies struct {
	In            io.ReadCloser
	Out           io.Writer
	ErrOut        io.Writer
	IsStdoutTTY   func() bool
	CurrentRepo   func() (repository.Repository, error)
	ClientFactory api.Factory
}

// MainDependencies returns production dependencies.
func MainDependencies() Dependencies {
	return Dependencies{
		In:            os.Stdin,
		Out:           os.Stdout,
		ErrOut:        os.Stderr,
		IsStdoutTTY:   func() bool { return term.IsTerminal(os.Stdout) },
		CurrentRepo:   repository.Current,
		ClientFactory: api.NewClient,
	}
}

// NewRootCmd builds the extension command.
func NewRootCmd(deps Dependencies, version string) *cobra.Command {
	command := &cobra.Command{
		Use:           "pr-artifact",
		Short:         "Create, replace, or list pull request artifacts",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version,
	}
	command.AddCommand(NewUpsertCmd(deps, nil))
	command.AddCommand(NewListCmd(deps, nil))
	return command
}
