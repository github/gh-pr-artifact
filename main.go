package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact"
	"github.com/spf13/cobra"
)

var version = "dev"

type exitCode int

const (
	exitOK     exitCode = 0
	exitError  exitCode = 1
	exitCancel exitCode = 2
)

func main() {
	os.Exit(int(mainRun()))
}

// mainRun runs the command and reports its errors the way gh does.
func mainRun() exitCode {
	f := factory.New(version)
	stderr := f.IOStreams.ErrOut

	rootCmd := artifact.NewCmdArtifact(f)
	rootCmd.Use = "pr-artifact <command>"
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	rootCmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		if err == cmdutil.SilentError {
			return err
		}
		return cmdutil.FlagErrorWrap(err)
	})
	factory.EnableRepoOverride(rootCmd, f)

	cmd, err := rootCmd.ExecuteC()
	if err == nil {
		return exitOK
	}

	if err == cmdutil.SilentError {
		return exitError
	} else if cmdutil.IsUserCancellation(err) {
		return exitCancel
	} else if _, ok := errors.AsType[*iostreams.ErrClosedPagerPipe](err); ok {
		return exitOK
	} else if noResultsError, ok := errors.AsType[cmdutil.NoResultsError](err); ok {
		if f.IOStreams.IsStdoutTTY() {
			fmt.Fprintln(stderr, noResultsError.Error())
		}
		// no results is not a command failure
		return exitOK
	}

	printError(stderr, err, cmd)

	if httpErr, ok := errors.AsType[api.HTTPError](err); ok && httpErr.StatusCode == 401 {
		fmt.Fprintln(stderr, "Try authenticating with:  gh auth login")
	} else if msg := httpErr.ScopesSuggestion(); msg != "" {
		fmt.Fprintln(stderr, msg)
	}

	return exitError
}

func printError(out io.Writer, err error, cmd *cobra.Command) {
	if dnsError, ok := errors.AsType[*net.DNSError](err); ok {
		fmt.Fprintf(out, "error connecting to %s\n", dnsError.Name)
		fmt.Fprintln(out, "check your internet connection or https://githubstatus.com")
		return
	}

	fmt.Fprintln(out, err)

	if _, ok := errors.AsType[*cmdutil.FlagError](err); ok || strings.HasPrefix(err.Error(), "unknown command ") {
		if !strings.HasSuffix(err.Error(), "\n") {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, cmd.UsageString())
	}
}
