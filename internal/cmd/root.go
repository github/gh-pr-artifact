package cmd

import (
	"io"
	"os"

	"github.com/cli/go-gh/v2/pkg/browser"
	"github.com/cli/go-gh/v2/pkg/prompter"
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
	TerminalWidth func() (int, error)
	CanPrompt     func() bool
	Confirm       func(string, bool) (bool, error)
	Browse        func(string) error
	CurrentRepo   func() (repository.Repository, error)
	ClientFactory api.Factory
}

// MainDependencies returns production dependencies.
func MainDependencies() Dependencies {
	return Dependencies{
		In:          os.Stdin,
		Out:         os.Stdout,
		ErrOut:      os.Stderr,
		IsStdoutTTY: func() bool { return term.IsTerminal(os.Stdout) },
		TerminalWidth: func() (int, error) {
			width, _, err := term.FromEnv().Size()
			return width, err
		},
		CanPrompt:     func() bool { return term.IsTerminal(os.Stdin) && term.IsTerminal(os.Stdout) },
		Confirm:       prompter.New(os.Stdin, os.Stdout, os.Stderr).Confirm,
		Browse:        browser.New("", os.Stdout, os.Stderr).Browse,
		CurrentRepo:   repository.Current,
		ClientFactory: api.NewClient,
	}
}

// NewRootCmd builds the extension command.
func NewRootCmd(deps Dependencies, version string) *cobra.Command {
	command := &cobra.Command{
		Use:           "pr-artifact",
		Short:         "Work with pull request artifacts",
		Long:          "Work with pull request artifacts: Markdown and HTML documents attached to a pull request.\nThey are not GitHub Actions artifacts; to download those, use `gh run download`.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version,
	}
	command.AddCommand(NewPublishCmd(deps))
	command.AddCommand(NewEditCmd(deps))
	command.AddCommand(NewViewCmd(deps))
	command.AddCommand(NewDeleteCmd(deps))
	command.AddCommand(NewListCmd(deps, nil))
	return command
}
