package list

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/internal/tableprinter"
	"github.com/github/gh-pr-artifact/internal/text"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/shared"
	"github.com/spf13/cobra"
)

// ListOptions holds the flags and dependencies of gh pr-artifact list.
type ListOptions struct {
	IO       *iostreams.IOStreams
	BaseRepo func() (ghrepo.Interface, error)
	Client   func() (client.ArtifactClient, error)
	Exporter cmdutil.Exporter
	Now      func() time.Time

	PullNumber int
	// Limit is the most artifacts to list. 0 lists every artifact.
	Limit int
	Type  string
	// CommitOID selects versions: a full commit OID, current, all, or empty
	// for the API's default, which is current.
	CommitOID string
}

// NewCmdList creates the gh pr-artifact list command.
func NewCmdList(f *factory.Factory, runF func(*ListOptions) error) *cobra.Command {
	opts := &ListOptions{
		IO:  f.IOStreams,
		Now: time.Now,
	}

	cmd := &cobra.Command{
		Use:   "list {<pull-request-number> | <pull-request-url>}",
		Short: "List artifacts on a pull request (preview)",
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
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("limit") && opts.Limit < 1 {
				return cmdutil.FlagErrorf("invalid limit: %v", opts.Limit)
			}
			if err := shared.ValidateCommit(opts.CommitOID, true); err != nil {
				return err
			}

			var err error
			opts.PullNumber, opts.BaseRepo, err = shared.ParsePullArg(args[0], f.BaseRepo)
			if err != nil {
				return cmdutil.FlagErrorWrap(err)
			}
			opts.Client = shared.ClientFunc(f)

			if runF != nil {
				return runF(opts)
			}
			return listRun(opts)
		},
	}

	cmd.Flags().IntVarP(&opts.Limit, "limit", "L", 0, "Maximum number of artifacts to fetch")
	cmdutil.StringEnumFlag(cmd, &opts.Type, "type", "", "", client.Types, "Filter by type")
	cmd.Flags().StringVar(&opts.CommitOID, "commit", "", "Select versions for a full commit `OID`, current, or all (defaults to current)")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, client.ArtifactFields)

	return cmd
}

func listRun(opts *ListOptions) error {
	repo, err := opts.BaseRepo()
	if err != nil {
		return err
	}

	c, err := opts.Client()
	if err != nil {
		return err
	}

	artifacts, err := listArtifacts(c, repo, opts.PullNumber, opts.CommitOID, opts.Type, opts.Limit)
	if err != nil {
		return err
	}

	if opts.Exporter != nil {
		return opts.Exporter.Write(opts.IO, artifacts)
	}

	pullRef := fmt.Sprintf("%s#%d", ghrepo.FullName(repo), opts.PullNumber)
	if len(artifacts) == 0 {
		if opts.Type != "" {
			return cmdutil.NewNoResultsError(fmt.Sprintf("no artifacts match your search on %s", pullRef))
		}
		return cmdutil.NewNoResultsError(fmt.Sprintf("no artifacts found on %s", pullRef))
	}

	if err := opts.IO.StartPager(); err == nil {
		defer opts.IO.StopPager()
	} else {
		fmt.Fprintf(opts.IO.ErrOut, "failed to start pager: %v\n", err)
	}

	if opts.IO.IsStdoutTTY() {
		fmt.Fprintf(opts.IO.Out, "\n%s\n\n", listHeader(pullRef, len(artifacts), opts.Type != ""))
	}
	return printArtifacts(opts.IO, opts.Now(), artifacts)
}

// listArtifacts lists the artifacts of one type, or of every type when
// artifactType is empty. The API can't filter by type, so a type filter lists
// every artifact, then filters them and applies the limit.
func listArtifacts(c client.ArtifactClient, repo ghrepo.Interface, pullNumber int, commitOID, artifactType string, limit int) ([]client.Artifact, error) {
	if artifactType == "" {
		return c.List(repo, pullNumber, commitOID, limit)
	}

	artifacts, err := c.List(repo, pullNumber, commitOID, 0)
	if err != nil {
		return nil, err
	}
	artifacts = slices.DeleteFunc(artifacts, func(a client.Artifact) bool { return a.Type != artifactType })
	if limit > 0 && len(artifacts) > limit {
		artifacts = artifacts[:limit]
	}
	return artifacts, nil
}

// listHeader counts the artifacts shown. Without a total count from the API,
// it can't say how many there are in all.
func listHeader(pullRef string, count int, filtered bool) string {
	header := fmt.Sprintf("Showing %s on %s", text.Pluralize(count, "artifact"), pullRef)
	if !filtered {
		return header
	}
	if count == 1 {
		return header + " that matches your search"
	}
	return header + " that match your search"
}

// printArtifacts prints a table of artifacts. In a terminal, commits are
// abbreviated.
func printArtifacts(ios *iostreams.IOStreams, now time.Time, artifacts []client.Artifact) error {
	cs := ios.ColorScheme()
	tp := tableprinter.New(ios, tableprinter.WithHeader("Number", "Name", "Type", "Commit", "Updated"))
	for _, a := range artifacts {
		tp.AddField(strconv.Itoa(a.Number))
		tp.AddField(text.RemoveExcessiveWhitespace(a.Name))
		tp.AddField(a.Type)
		commit := a.CommitOID
		if tp.IsTTY() {
			commit = shared.ShortOID(commit)
		}
		tp.AddField(commit, tableprinter.WithColor(cs.Muted))
		if a.UpdatedAt != nil {
			tp.AddTimeField(now, *a.UpdatedAt, cs.Muted)
		} else {
			tp.AddField("")
		}
		tp.EndRow()
	}
	return tp.Render()
}
