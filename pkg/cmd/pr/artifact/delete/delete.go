package delete

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/internal/text"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/shared"
	"github.com/spf13/cobra"
)

// DeleteOptions holds the flags and dependencies of gh pr-artifact delete.
type DeleteOptions struct {
	IO       *iostreams.IOStreams
	BaseRepo func() (ghrepo.Interface, error)
	Client   func() (client.ArtifactClient, error)
	Prompter factory.Prompter

	PullNumber int
	Artifacts  []shared.Identifier
	// Confirmed skips the confirmation prompt. It is required when gh can't
	// prompt.
	Confirmed bool
}

// NewCmdDelete creates the gh pr-artifact delete command.
func NewCmdDelete(f *factory.Factory, runF func(*DeleteOptions) error) *cobra.Command {
	opts := &DeleteOptions{
		IO:       f.IOStreams,
		Prompter: f.Prompter,
	}

	cmd := &cobra.Command{
		Use:   "delete {<pull-request> <artifact-number-or-name>... | <artifact-url>...}",
		Short: "Delete pull request artifacts (preview)",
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
		Args: cmdutil.MinimumArgs(1, shared.MissingArtifactMessage),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			opts.PullNumber, opts.BaseRepo, opts.Artifacts, err = shared.ParseArtifactArgs(args, f.BaseRepo, true)
			if err != nil {
				return cmdutil.FlagErrorWrap(err)
			}

			if !opts.IO.CanPrompt() && !opts.Confirmed {
				return cmdutil.FlagErrorf("--yes required when not running interactively")
			}
			opts.Client = shared.ClientFunc(f)

			if runF != nil {
				return runF(opts)
			}
			return deleteRun(opts)
		},
	}

	cmd.Flags().BoolVar(&opts.Confirmed, "yes", false, "Confirm deletion without prompting")

	return cmd
}

// lookup is what gh learned about one artifact before deleting it.
type lookup struct {
	id shared.Identifier
	// label names the artifact in the prompt and result lines: its number
	// and name, or the quoted name it was given by.
	label string
	err   error
}

func deleteRun(opts *DeleteOptions) error {
	repo, err := opts.BaseRepo()
	if err != nil {
		return err
	}

	c, err := opts.Client()
	if err != nil {
		return err
	}

	// Every number is looked up before anything is deleted: the prompt and the
	// result lines name each artifact, and without --yes one failed lookup
	// stops the command. A name selects the caller's own artifact, which the
	// server resolves when deleting, so it isn't looked up.
	lookups := make([]lookup, 0, len(opts.Artifacts))
	for _, id := range opts.Artifacts {
		l := lookup{id: id, label: id.Label()}
		if id.Name == "" {
			a, err := c.Get(repo, opts.PullNumber, id.Number)
			if err != nil {
				l.err = err
			} else {
				l.label = fmt.Sprintf("%d (%s)", id.Number, text.RemoveExcessiveWhitespace(a.Name))
			}
		}
		lookups = append(lookups, l)
	}

	pullRef := fmt.Sprintf("%s#%d", ghrepo.FullName(repo), opts.PullNumber)
	cs := opts.IO.ColorScheme()

	if !opts.Confirmed {
		hasLookupFailure := slices.ContainsFunc(lookups, func(l lookup) bool { return l.err != nil })
		if hasLookupFailure {
			for _, l := range lookups {
				if l.err != nil {
					printFailure(opts.IO, l.id, l.err)
				}
			}
			fmt.Fprintln(opts.IO.ErrOut, "No artifacts were deleted.")
			return cmdutil.SilentError
		}

		fmt.Fprintf(opts.IO.Out, "%s Deleted artifacts cannot be recovered.\n", cs.WarningIcon())
		confirmed, err := opts.Prompter.Confirm(confirmationPrompt(lookups, pullRef), false)
		if err != nil {
			return err
		}
		if !confirmed {
			return cmdutil.CancelError
		}
	}

	failed := false
	for _, l := range lookups {
		if l.err != nil {
			printFailure(opts.IO, l.id, l.err)
			failed = true
			continue
		}
		if err := c.Delete(repo, opts.PullNumber, l.id.String()); err != nil {
			printFailure(opts.IO, l.id, err)
			failed = true
			continue
		}
		// Like gh issue delete, a deleted artifact is reported on stderr, and
		// only in a terminal: a script already knows the artifacts it passed.
		if opts.IO.IsStdoutTTY() {
			fmt.Fprintf(opts.IO.ErrOut, "%s Deleted artifact %s from %s\n", cs.SuccessIconWithColor(cs.Red), l.label, pullRef)
		}
	}

	if failed {
		return cmdutil.SilentError
	}
	return nil
}

// printFailure reports an artifact gh couldn't delete, on stderr. In a
// terminal, it's the failure line the other artifact commands print. Piped,
// it's "<number-or-name>: <reason>", like gh codespace delete, with the same
// reason.
func printFailure(ios *iostreams.IOStreams, id shared.Identifier, err error) {
	if !ios.IsStdoutTTY() {
		fmt.Fprintf(ios.ErrOut, "%s: %s\n", text.RemoveExcessiveWhitespace(id.String()), shared.FailureReason(err))
		return
	}
	shared.PrintFailure(ios, shared.Result{Number: id.Number, Name: text.RemoveExcessiveWhitespace(id.Name)}, "delete artifact "+id.Label(), err)
}

// confirmationPrompt asks once for every artifact, naming each one, such as
// "Delete artifacts 7 (report) and "notes" from OWNER/REPO#123?".
func confirmationPrompt(lookups []lookup, pullRef string) string {
	artifacts := make([]string, 0, len(lookups))
	for _, l := range lookups {
		artifacts = append(artifacts, l.label)
	}
	noun := "artifact"
	if len(artifacts) > 1 {
		noun = "artifacts"
	}
	return fmt.Sprintf("Delete %s %s from %s?", noun, joinList(artifacts), pullRef)
}

// joinList joins items the way the prompt reads them: "a", "a and b", or
// "a, b, and c".
func joinList(items []string) string {
	switch len(items) {
	case 0, 1:
		return strings.Join(items, "")
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}
