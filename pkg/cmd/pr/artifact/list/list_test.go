package list

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MakeNowJust/heredoc"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/google/shlex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCmdList(t *testing.T) {
	oid := strings.Repeat("a", 40)
	sha256OID := strings.Repeat("b", 64)

	tests := []struct {
		name        string
		args        string
		ghRepo      string
		wantOpts    ListOptions
		wantRepo    string
		wantErr     string
		wantFlagErr bool
	}{
		{
			name:     "a pull request number",
			args:     "142",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "a pull request URL names the repository and host",
			args:     "https://ghe.monas-cafe.example/monalisa/monas-cafe/pull/142",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "ghe.monas-cafe.example/monalisa/monas-cafe",
		},
		{
			name:     "-R selects the repository",
			args:     "142 -R monalisa/monas-cafe",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "GH_REPO selects the repository",
			args:     "142",
			ghRepo:   "monalisa/monas-cafe",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "a pull request URL wins over -R",
			args:     "https://github.com/monalisa/monas-cafe/pull/142 -R OWNER/REPO",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "--limit",
			args:     "142 --limit 2",
			wantOpts: ListOptions{PullNumber: 142, Limit: 2},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "-L",
			args:     "142 -L 2",
			wantOpts: ListOptions{PullNumber: 142, Limit: 2},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:        "--limit 0",
			args:        "142 --limit 0",
			wantErr:     "invalid limit: 0",
			wantFlagErr: true,
		},
		{
			name:        "a negative --limit",
			args:        "142 --limit -1",
			wantErr:     "invalid limit: -1",
			wantFlagErr: true,
		},
		{
			name:     "--type embedded_html",
			args:     "142 --type embedded_html",
			wantOpts: ListOptions{PullNumber: 142, Type: "embedded_html"},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:    "an unknown --type",
			args:    "142 --type link",
			wantErr: `invalid argument "link" for "--type" flag: valid values are {generic|embedded_html}`,
		},
		{
			name:     "--commit with a full OID",
			args:     "142 --commit " + oid,
			wantOpts: ListOptions{PullNumber: 142, CommitOID: oid},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "--commit with a full SHA-256 OID",
			args:     "142 --commit " + sha256OID,
			wantOpts: ListOptions{PullNumber: 142, CommitOID: sha256OID},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "--commit current",
			args:     "142 --commit current",
			wantOpts: ListOptions{PullNumber: 142, CommitOID: "current"},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "--commit all",
			args:     "142 --commit all",
			wantOpts: ListOptions{PullNumber: 142, CommitOID: "all"},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:        "--commit with an abbreviated OID",
			args:        "142 --commit aaaaaaa",
			wantErr:     "`--commit` must be a full 40 or 64 character lowercase hex OID, current, or all",
			wantFlagErr: true,
		},
		{
			name:        "--commit with an uppercase OID",
			args:        "142 --commit " + strings.ToUpper(oid),
			wantErr:     "`--commit` must be a full 40 or 64 character lowercase hex OID, current, or all",
			wantFlagErr: true,
		},
		{
			name:     "--json",
			args:     "142 --json number,commitOid",
			wantOpts: ListOptions{PullNumber: 142},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:    "no pull request",
			args:    "",
			wantErr: "accepts 1 arg(s), received 0",
		},
		{
			name:        "an argument that isn't a pull request",
			args:        "OAuth",
			wantErr:     `invalid pull request number or URL: "OAuth"`,
			wantFlagErr: true,
		},
		{
			name:        "an issue URL",
			args:        "https://github.com/monalisa/monas-cafe/issues/142",
			wantErr:     `invalid pull request URL: "https://github.com/monalisa/monas-cafe/issues/142"`,
			wantFlagErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GH_REPO", tt.ghRepo)
			ios, _, _, _ := iostreams.Test()
			f := &factory.Factory{
				IOStreams: ios,
				BaseRepo: func() (ghrepo.Interface, error) {
					return ghrepo.New("OWNER", "REPO"), nil
				},
			}

			var gotOpts *ListOptions
			cmd := NewCmdList(f, func(opts *ListOptions) error {
				gotOpts = opts
				return nil
			})
			// The root command adds -R and its hook, which replaces
			// f.BaseRepo before RunE.
			factory.EnableRepoOverride(cmd, f)

			argv, err := shlex.Split(tt.args)
			require.NoError(t, err)
			cmd.SetArgs(argv)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			_, err = cmd.ExecuteC()

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				if tt.wantFlagErr {
					var flagErr *cmdutil.FlagError
					require.ErrorAs(t, err, &flagErr)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOpts.PullNumber, gotOpts.PullNumber)
			assert.Equal(t, tt.wantOpts.Limit, gotOpts.Limit)
			assert.Equal(t, tt.wantOpts.Type, gotOpts.Type)
			assert.Equal(t, tt.wantOpts.CommitOID, gotOpts.CommitOID)

			repo, err := gotOpts.BaseRepo()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, repo.RepoHost()+"/"+ghrepo.FullName(repo))
		})
	}
}

func TestListRun(t *testing.T) {
	now := time.Date(2026, 9, 24, 23, 0, 0, 0, time.UTC)
	hoursAgo := func(h int) *time.Time {
		t := now.Add(-time.Duration(h) * time.Hour)
		return &t
	}

	headOID := "1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e"
	oldOID := "9f8e7d6c5b4a39281706f5e4d3c2b1a098765432"
	const pullPage = "https://github.com/monalisa/monas-cafe/pull/142"
	coverage := client.Artifact{ID: 6626, Number: 1, Type: "generic", Name: "Coverage report", CommitOID: headOID, UpdatedAt: hoursAgo(2), URL: pullPage + "/artifacts/1"}
	screenshots := client.Artifact{ID: 6627, Number: 2, Type: "embedded_html", Name: "Visual diff", CommitOID: oldOID, UpdatedAt: hoursAgo(24), URL: pullPage + "/artifacts/2"}
	notes := client.Artifact{ID: 6628, Number: 3, Type: "generic", Name: "Review notes", UpdatedAt: hoursAgo(72), URL: pullPage + "/artifacts/3"}
	perf := client.Artifact{ID: 6629, Number: 4, Type: "embedded_html", Name: "Perf dashboard", CommitOID: headOID, UpdatedAt: hoursAgo(1), URL: pullPage + "/artifacts/4"}

	jsonExporter := func(fields ...string) cmdutil.Exporter {
		e := cmdutil.NewJSONExporter()
		e.SetFields(fields)
		return e
	}

	// A pager command with an unterminated quote fails before any process
	// starts, so a row can see whether list started the pager.
	const brokenPager = "'"

	tests := []struct {
		name          string
		opts          ListOptions
		tty           bool
		pager         string
		artifacts     []client.Artifact
		listErr       error
		wantCalls     []string
		wantStdout    string
		wantStderr    string
		wantErr       string
		wantNoResults bool
	}{
		{
			name:      "a table in a terminal abbreviates commits",
			opts:      ListOptions{PullNumber: 142},
			tty:       true,
			artifacts: []client.Artifact{coverage, screenshots, notes},
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: heredoc.Doc(`

				Showing 3 artifacts on monalisa/monas-cafe#142

				NUMBER  NAME             TYPE           COMMIT   UPDATED
				1       Coverage report  generic        1d2e3f4  about 2 hours ago
				2       Visual diff      embedded_html  9f8e7d6  about 1 day ago
				3       Review notes     generic                 about 3 days ago
			`),
		},
		{
			name:      "one artifact",
			opts:      ListOptions{PullNumber: 142},
			tty:       true,
			artifacts: []client.Artifact{coverage},
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: heredoc.Doc(`

				Showing 1 artifact on monalisa/monas-cafe#142

				NUMBER  NAME             TYPE     COMMIT   UPDATED
				1       Coverage report  generic  1d2e3f4  about 2 hours ago
			`),
		},
		{
			name:      "piped output prints full commits and times",
			opts:      ListOptions{PullNumber: 142},
			artifacts: []client.Artifact{coverage, screenshots, notes},
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: "1\tCoverage report\tgeneric\t" + headOID + "\t2026-09-24T21:00:00Z\n" +
				"2\tVisual diff\tembedded_html\t" + oldOID + "\t2026-09-23T23:00:00Z\n" +
				"3\tReview notes\tgeneric\t\t2026-09-21T23:00:00Z\n",
		},
		{
			name: "names are cleaned up, and a null update time leaves the field empty",
			opts: ListOptions{PullNumber: 142},
			artifacts: []client.Artifact{
				{Number: 3, Type: "generic", Name: "  Review\tnotes\n\n draft "},
			},
			wantCalls:  []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: "3\tReview notes draft\tgeneric\t\t\n",
		},
		{
			name:       "--commit and --limit are passed to the API",
			opts:       ListOptions{PullNumber: 142, CommitOID: "all", Limit: 2},
			artifacts:  []client.Artifact{coverage, screenshots},
			wantCalls:  []string{`List monalisa/monas-cafe#142 commit="all" limit=2`},
			wantStdout: "1\tCoverage report\tgeneric\t" + headOID + "\t2026-09-24T21:00:00Z\n2\tVisual diff\tembedded_html\t" + oldOID + "\t2026-09-23T23:00:00Z\n",
		},
		{
			name:      "--type filters every artifact, then applies --limit",
			opts:      ListOptions{PullNumber: 142, Type: "embedded_html", Limit: 1},
			tty:       true,
			artifacts: []client.Artifact{coverage, screenshots, notes, perf},
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: heredoc.Doc(`

				Showing 1 artifact on monalisa/monas-cafe#142 that matches your search

				NUMBER  NAME         TYPE           COMMIT   UPDATED
				2       Visual diff  embedded_html  9f8e7d6  about 1 day ago
			`),
		},
		{
			name:      "--type with several matches",
			opts:      ListOptions{PullNumber: 142, Type: "generic", CommitOID: headOID},
			tty:       true,
			artifacts: []client.Artifact{coverage, screenshots, notes},
			wantCalls: []string{fmt.Sprintf(`List monalisa/monas-cafe#142 commit=%q limit=0`, headOID)},
			wantStdout: heredoc.Doc(`

				Showing 2 artifacts on monalisa/monas-cafe#142 that match your search

				NUMBER  NAME             TYPE     COMMIT   UPDATED
				1       Coverage report  generic  1d2e3f4  about 2 hours ago
				3       Review notes     generic           about 3 days ago
			`),
		},
		{
			name:       "--json keeps full commits and nulls",
			opts:       ListOptions{PullNumber: 142, Exporter: jsonExporter("number", "commitOid", "updatedByActor")},
			tty:        true,
			artifacts:  []client.Artifact{coverage, notes},
			wantCalls:  []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: `[{"commitOid":"` + headOID + `","number":1,"updatedByActor":null},{"commitOid":null,"number":3,"updatedByActor":null}]` + "\n",
		},
		{
			name:       "--json with no artifacts prints an empty array",
			opts:       ListOptions{PullNumber: 142, Exporter: jsonExporter("number")},
			tty:        true,
			artifacts:  []client.Artifact{},
			wantCalls:  []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: "[]\n",
		},
		{
			name:      "a pager that fails to start is reported, and the table still prints",
			opts:      ListOptions{PullNumber: 142},
			tty:       true,
			pager:     brokenPager,
			artifacts: []client.Artifact{coverage},
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantStdout: heredoc.Doc(`

				Showing 1 artifact on monalisa/monas-cafe#142

				NUMBER  NAME             TYPE     COMMIT   UPDATED
				1       Coverage report  generic  1d2e3f4  about 2 hours ago
			`),
			wantStderr: "failed to start pager: EOF found when expecting closing quote\n",
		},
		{
			name:          "no artifacts",
			opts:          ListOptions{PullNumber: 142},
			tty:           true,
			artifacts:     []client.Artifact{},
			wantCalls:     []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantErr:       "no artifacts found on monalisa/monas-cafe#142",
			wantNoResults: true,
		},
		{
			name:          "no artifacts when piped",
			opts:          ListOptions{PullNumber: 142},
			artifacts:     []client.Artifact{},
			wantCalls:     []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantErr:       "no artifacts found on monalisa/monas-cafe#142",
			wantNoResults: true,
		},
		{
			name:          "no artifacts match --type",
			opts:          ListOptions{PullNumber: 142, Type: "embedded_html"},
			tty:           true,
			artifacts:     []client.Artifact{coverage, notes},
			wantCalls:     []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantErr:       "no artifacts match your search on monalisa/monas-cafe#142",
			wantNoResults: true,
		},
		{
			name:      "an API error is returned as the API gives it",
			opts:      ListOptions{PullNumber: 142},
			tty:       true,
			listErr:   errors.New("HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts?per_page=100)"),
			wantCalls: []string{`List monalisa/monas-cafe#142 commit="" limit=0`},
			wantErr:   "HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts?per_page=100)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ios, _, stdout, stderr := iostreams.Test()
			ios.SetStdinTTY(tt.tty)
			ios.SetStdoutTTY(tt.tty)
			ios.SetStderrTTY(tt.tty)
			ios.SetPager(tt.pager)

			var calls []string
			mock := &client.ArtifactClientMock{
				ListFunc: func(r ghrepo.Interface, pullNumber int, commitOID string, limit int) ([]client.Artifact, error) {
					calls = append(calls, fmt.Sprintf("List %s#%d commit=%q limit=%d", ghrepo.FullName(r), pullNumber, commitOID, limit))
					return tt.artifacts, tt.listErr
				},
			}

			opts := tt.opts
			opts.IO = ios
			opts.BaseRepo = func() (ghrepo.Interface, error) { return ghrepo.New("monalisa", "monas-cafe"), nil }
			opts.Client = func() (client.ArtifactClient, error) { return mock, nil }
			opts.Now = func() time.Time { return now }

			err := listRun(&opts)

			assert.Equal(t, tt.wantCalls, calls)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				if tt.wantNoResults {
					var noResults cmdutil.NoResultsError
					require.ErrorAs(t, err, &noResults)
				}
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantStdout, stdout.String())
			assert.Equal(t, tt.wantStderr, stderr.String())
		})
	}
}
