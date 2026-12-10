package view

import (
	"bytes"
	"errors"
	"fmt"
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

func TestNewCmdView(t *testing.T) {
	tests := []struct {
		name        string
		args        string
		ghRepo      string
		wantOpts    ViewOptions
		wantRepo    string
		wantErr     string
		wantFlagErr bool
	}{
		{
			name:     "a pull request number and an artifact number",
			args:     "142 2",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "a pull request URL names the repository",
			args:     "https://github.com/monalisa/monas-cafe/pull/142 2",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "-R selects the repository",
			args:     "142 2 -R monalisa/monas-cafe",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "GH_REPO selects the repository",
			args:     "142 2",
			ghRepo:   "monalisa/monas-cafe",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "an artifact URL names the host, repository, pull request and number",
			args:     "https://ghe.monas-cafe.example/monalisa/monas-cafe/pull/142/artifacts/3",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 3},
			wantRepo: "ghe.monas-cafe.example/monalisa/monas-cafe",
		},
		{
			name:     "an artifact URL wins over -R",
			args:     "https://github.com/monalisa/monas-cafe/pull/142/artifacts/3 -R OWNER/REPO",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 3},
			wantRepo: "github.com/monalisa/monas-cafe",
		},
		{
			name:     "--version",
			args:     "142 2 --version 5",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2, Version: 5},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:        "--version 0",
			args:        "142 2 --version 0",
			wantErr:     "invalid version: 0",
			wantFlagErr: true,
		},
		{
			name:        "a negative --version",
			args:        "142 2 --version -1",
			wantErr:     "invalid version: -1",
			wantFlagErr: true,
		},
		{
			name:        "--version with --json",
			args:        "142 2 --version 5 --json body",
			wantErr:     "specify only one of `--version` or `--json`",
			wantFlagErr: true,
		},
		{
			name:        "--version with --web",
			args:        "142 2 --version 1 --web",
			wantErr:     "specify only one of `--version` or `--web`",
			wantFlagErr: true,
		},
		{
			name:     "--web",
			args:     "142 2 --web",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2, WebMode: true},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:     "-w",
			args:     "142 2 -w",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2, WebMode: true},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:    "--web with --json",
			args:    "142 2 --web --json body",
			wantErr: "cannot use `--web` with `--json`",
		},
		{
			name:     "--json",
			args:     "142 2 --json number,commitOid,versions",
			wantOpts: ViewOptions{PullNumber: 142, ArtifactNumber: 2},
			wantRepo: "github.com/OWNER/REPO",
		},
		{
			name:        "a name is refused, since view takes numbers only",
			args:        "142 coverage",
			wantErr:     `invalid artifact number: "coverage"`,
			wantFlagErr: true,
		},
		{
			name:        "artifact number 0",
			args:        "142 0",
			wantErr:     `invalid artifact number: "0"`,
			wantFlagErr: true,
		},
		{
			name:        "a pull request number alone names no artifact",
			args:        "142",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "a pull request URL alone names no artifact",
			args:        "https://github.com/monalisa/monas-cafe/pull/142",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "a mistyped artifact URL",
			args:        "https://github.com/monalisa/monas-cafe/pull/142/files",
			wantErr:     `invalid artifact URL: "https://github.com/monalisa/monas-cafe/pull/142/files"`,
			wantFlagErr: true,
		},
		{
			name:        "no arguments",
			args:        "",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "three arguments",
			args:        "142 2 3",
			wantErr:     "too many arguments",
			wantFlagErr: true,
		},
		{
			name: "two artifact URLs",
			args: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/2 " +
				"https://github.com/monalisa/monas-cafe/pull/142/artifacts/3",
			wantErr:     "too many arguments",
			wantFlagErr: true,
		},
		{
			name:        "a pull request argument that isn't a pull request",
			args:        "OAuth 2",
			wantErr:     `invalid pull request number or URL: "OAuth"`,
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

			var gotOpts *ViewOptions
			cmd := NewCmdView(f, func(opts *ViewOptions) error {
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
			assert.Equal(t, tt.wantOpts.ArtifactNumber, gotOpts.ArtifactNumber)
			assert.Equal(t, tt.wantOpts.Version, gotOpts.Version)
			assert.Equal(t, tt.wantOpts.WebMode, gotOpts.WebMode)

			repo, err := gotOpts.BaseRepo()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, repo.RepoHost()+"/"+ghrepo.FullName(repo))
		})
	}
}

// browserStub records the URLs it's asked to open.
type browserStub struct {
	urls []string
	err  error
}

func (b *browserStub) Browse(url string) error {
	b.urls = append(b.urls, url)
	return b.err
}

func TestViewRun(t *testing.T) {
	// Markdown rendering reads these, so the operator's settings can't change
	// the output.
	t.Setenv("GLAMOUR_STYLE", "")
	t.Setenv("GH_MDWIDTH", "")

	now := time.Date(2026, 9, 24, 23, 30, 0, 0, time.UTC)
	at := func(value string) *time.Time {
		ts, err := time.Parse(time.RFC3339, value)
		require.NoError(t, err)
		return &ts
	}
	hubot := &client.Actor{ID: 2, Login: "hubot"}
	monalisa := &client.Actor{ID: 1, Login: "monalisa"}
	headOID := "1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e"
	oldOID := "9f8e7d6c5b4a39281706f5e4d3c2b1a098765432"

	// Artifact 7 on pull request 142, with three versions. Version 1 was
	// saved with no commit, and version 2 renamed it.
	const coverageBody = "# Coverage\n\nAll packages pass."
	const coveragePage = "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7"
	coverage := &client.ArtifactWithVersions{
		Artifact: client.Artifact{
			ID:             6626,
			Number:         7,
			Type:           "generic",
			Name:           "Coverage report",
			Body:           coverageBody,
			CommitOID:      headOID,
			Creator:        monalisa,
			UpdatedByActor: hubot,
			CreatedAt:      at("2026-09-21T23:00:00Z"),
			UpdatedAt:      at("2026-09-24T21:00:00Z"),
			URL:            coveragePage,
		},
		Versions: []client.Version{
			{Version: 3, Name: "Coverage report", Body: coverageBody, CommitOID: headOID, Actor: hubot, CreatedAt: at("2026-09-24T21:00:00Z")},
			{Version: 2, Name: "Coverage report", Body: "# Coverage\n\nOne package fails.", CommitOID: oldOID, Actor: hubot, CreatedAt: at("2026-09-23T23:00:00Z")},
			{Version: 1, Name: "Coverage", Body: "# Coverage", Actor: monalisa, CreatedAt: at("2026-09-21T23:00:00Z")},
		},
	}

	// Artifact 1 on pull request 166, an HTML document saved once.
	const dashboardHTML = "<!doctype html>\n<html>\n<body><h1>Perf</h1><p>p95 120ms</p></body>\n</html>\n"
	const dashboardPage = "https://github.com/monalisa/monas-cafe/pull/166/artifacts/1"
	dashboard := &client.ArtifactWithVersions{
		Artifact: client.Artifact{
			Number:         1,
			Type:           "embedded_html",
			Name:           "Perf dashboard",
			Body:           dashboardHTML,
			CommitOID:      headOID,
			Creator:        monalisa,
			UpdatedByActor: monalisa,
			CreatedAt:      at("2026-09-24T22:00:00Z"),
			UpdatedAt:      at("2026-09-24T22:00:00Z"),
			URL:            dashboardPage,
		},
		Versions: []client.Version{
			{Version: 1, Name: "Perf dashboard", Body: dashboardHTML, CommitOID: headOID, Actor: monalisa, CreatedAt: at("2026-09-24T22:00:00Z")},
		},
	}

	// An artifact whose users the API returned as null, and whose first
	// version has no time either. Its name needs cleaning up.
	ghosts := &client.ArtifactWithVersions{
		Artifact: client.Artifact{
			Number:    7,
			Type:      "generic",
			Name:      "  Coverage\treport\n\n draft ",
			Body:      "Pending.",
			CreatedAt: at("2026-09-23T23:00:00Z"),
			UpdatedAt: at("2026-09-24T21:00:00Z"),
			URL:       coveragePage,
		},
		Versions: []client.Version{
			{Version: 2, Name: "Coverage report", Body: "Pending.", CreatedAt: at("2026-09-24T21:00:00Z")},
			{Version: 1, Name: "Coverage report", Body: "Pending.", Actor: monalisa},
		},
	}

	// An artifact whose users, commit and times the API returned as null,
	// with no versions.
	nulls := &client.ArtifactWithVersions{
		Artifact: client.Artifact{Number: 7, Type: "generic", Name: "Coverage report", Body: "Pending.", URL: coveragePage},
	}

	jsonExporter := func(fields ...string) cmdutil.Exporter {
		e := cmdutil.NewJSONExporter()
		e.SetFields(fields)
		return e
	}

	// A pager command with an unterminated quote fails before any process
	// starts, so a row can see whether view started the pager.
	const brokenPager = "'"

	tests := []struct {
		name        string
		opts        ViewOptions
		tty         bool
		pager       string
		artifact    *client.ArtifactWithVersions
		getErr      error
		browseErr   error
		wantCalls   []string
		wantStdout  string
		wantStderr  string
		wantBrowsed []string
		wantErr     string
	}{
		{
			name:      "a document in a terminal, with its commit and edit history",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7},
			tty:       true,
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: heredoc.Doc(`
				Coverage report monalisa/monas-cafe#142
				Artifact 7 • generic • commit 1d2e3f4 • monalisa created about 3 days ago • hubot updated about 2 hours ago


				  # Coverage                                                                  
				                                                                              
				  All packages pass.                                                          


				Edit history
				3  hubot     about 2 hours ago  1d2e3f4  Current
				2  hubot     about 1 day ago    9f8e7d6
				1  monalisa  about 3 days ago          
				
				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/142/artifacts/7
			`),
		},
		{
			name:      "an HTML document in a terminal prints its source as stored",
			opts:      ViewOptions{PullNumber: 166, ArtifactNumber: 1},
			tty:       true,
			artifact:  dashboard,
			wantCalls: []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantStdout: heredoc.Doc(`
				Perf dashboard monalisa/monas-cafe#166
				Artifact 1 • embedded_html • commit 1d2e3f4 • monalisa created about 1 hour ago

				<!doctype html>
				<html>
				<body><h1>Perf</h1><p>p95 120ms</p></body>
				</html>

				Edit history
				1  monalisa  about 1 hour ago  1d2e3f4  Current

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/166/artifacts/1
			`),
		},
		{
			name: "an HTML document's source ends its own line",
			opts: ViewOptions{PullNumber: 166, ArtifactNumber: 1},
			tty:  true,
			artifact: &client.ArtifactWithVersions{
				Artifact: client.Artifact{Number: 1, Type: "embedded_html", Name: "Perf dashboard", Body: "<p>p95 120ms</p>", URL: dashboardPage},
			},
			wantCalls: []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantStdout: heredoc.Doc(`
				Perf dashboard monalisa/monas-cafe#166
				Artifact 1 • embedded_html

				<p>p95 120ms</p>

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/166/artifacts/1
			`),
		},
		{
			name:      "--version shows an earlier version and its commit, marked Viewing",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7, Version: 2},
			tty:       true,
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: heredoc.Doc(`
				Coverage report monalisa/monas-cafe#142
				Artifact 7 • generic • Version 2 • commit 9f8e7d6 • hubot updated about 1 day ago


				  # Coverage                                                                  
				                                                                              
				  One package fails.                                                          


				Edit history
				3  hubot     about 2 hours ago  1d2e3f4  Current
				2  hubot     about 1 day ago    9f8e7d6  Viewing
				1  monalisa  about 3 days ago          
				
				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/142/artifacts/7
			`),
		},
		{
			name:      "--version 1 shows who created the artifact, and its name then",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7, Version: 1},
			tty:       true,
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: heredoc.Doc(`
				Coverage monalisa/monas-cafe#142
				Artifact 7 • generic • Version 1 • monalisa created about 3 days ago


				  # Coverage                                                                  


				Edit history
				3  hubot     about 2 hours ago  1d2e3f4  Current
				2  hubot     about 1 day ago    9f8e7d6
				1  monalisa  about 3 days ago            Viewing

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/142/artifacts/7
			`),
		},
		{
			name:      "--version with the current version's number shows the current version",
			opts:      ViewOptions{PullNumber: 166, ArtifactNumber: 1, Version: 1},
			tty:       true,
			artifact:  dashboard,
			wantCalls: []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantStdout: heredoc.Doc(`
				Perf dashboard monalisa/monas-cafe#166
				Artifact 1 • embedded_html • commit 1d2e3f4 • monalisa created about 1 hour ago

				<!doctype html>
				<html>
				<body><h1>Perf</h1><p>p95 120ms</p></body>
				</html>

				Edit history
				1  monalisa  about 1 hour ago  1d2e3f4  Current

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/166/artifacts/1
			`),
		},
		{
			name:      "--version the API didn't return",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7, Version: 5},
			tty:       true,
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantErr:   "version 5 not found for artifact 7",
		},
		{
			name:      "null users show as ghost when their time exists, and names are cleaned up",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7},
			tty:       true,
			artifact:  ghosts,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: heredoc.Doc(`
				Coverage report draft monalisa/monas-cafe#142
				Artifact 7 • generic • ghost created about 1 day ago • ghost updated about 2 hours ago


				  Pending.                                                                    


				Edit history
				2  ghost     about 2 hours ago    Current
				1  monalisa                     

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/142/artifacts/7
			`),
		},
		{
			name:      "null times leave out their parts, and no versions leave out the edit history",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7},
			tty:       true,
			artifact:  nulls,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: heredoc.Doc(`
				Coverage report monalisa/monas-cafe#142
				Artifact 7 • generic


				  Pending.                                                                    


				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/142/artifacts/7
			`),
		},
		{
			name:      "piped output",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7},
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: "name:\tCoverage report\n" +
				"number:\t7\n" +
				"version:\t3\n" +
				"type:\tgeneric\n" +
				"commit:\t" + headOID + "\n" +
				"creator:\tmonalisa\n" +
				"created:\t2026-09-21T23:00:00Z\n" +
				"updated-by:\thubot\n" +
				"updated:\t2026-09-24T21:00:00Z\n" +
				"url:\t" + coveragePage + "\n" +
				"--\n" +
				coverageBody + "\n",
		},
		{
			name:      "piped output with --version takes the name, commit, editor and body from that version",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7, Version: 1},
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: "name:\tCoverage\n" +
				"number:\t7\n" +
				"version:\t1\n" +
				"type:\tgeneric\n" +
				"commit:\t\n" +
				"creator:\tmonalisa\n" +
				"created:\t2026-09-21T23:00:00Z\n" +
				"updated-by:\tmonalisa\n" +
				"updated:\t2026-09-21T23:00:00Z\n" +
				"url:\t" + coveragePage + "\n" +
				"--\n" +
				"# Coverage\n",
		},
		{
			name:      "piped output of an HTML document is the same as for any artifact",
			opts:      ViewOptions{PullNumber: 166, ArtifactNumber: 1},
			artifact:  dashboard,
			wantCalls: []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantStdout: "name:\tPerf dashboard\n" +
				"number:\t1\n" +
				"version:\t1\n" +
				"type:\tembedded_html\n" +
				"commit:\t" + headOID + "\n" +
				"creator:\tmonalisa\n" +
				"created:\t2026-09-24T22:00:00Z\n" +
				"updated-by:\tmonalisa\n" +
				"updated:\t2026-09-24T22:00:00Z\n" +
				"url:\t" + dashboardPage + "\n" +
				"--\n" +
				dashboardHTML + "\n",
		},
		{
			name:      "piped output leaves nulls and a missing version empty",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7},
			artifact:  nulls,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: "name:\tCoverage report\n" +
				"number:\t7\n" +
				"version:\t\n" +
				"type:\tgeneric\n" +
				"commit:\t\n" +
				"creator:\t\n" +
				"created:\t\n" +
				"updated-by:\t\n" +
				"updated:\t\n" +
				"url:\t" + coveragePage + "\n" +
				"--\n" +
				"Pending.\n",
		},
		{
			name:       "--json",
			opts:       ViewOptions{PullNumber: 142, ArtifactNumber: 7, Exporter: jsonExporter("number", "name", "commitOid", "updatedByActor", "url")},
			tty:        true,
			artifact:   coverage,
			wantCalls:  []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: `{"commitOid":"` + headOID + `","name":"Coverage report","number":7,"updatedByActor":{"id":2,"login":"hubot"},"url":"` + coveragePage + `"}` + "\n",
		},
		{
			name:      "--json with versions",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 7, Exporter: jsonExporter("versions")},
			artifact:  coverage,
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: `{"versions":[` +
				`{"actor":{"id":2,"login":"hubot"},"body":"# Coverage\n\nAll packages pass.","commitOid":"` + headOID + `","createdAt":"2026-09-24T21:00:00Z","name":"Coverage report","version":3},` +
				`{"actor":{"id":2,"login":"hubot"},"body":"# Coverage\n\nOne package fails.","commitOid":"` + oldOID + `","createdAt":"2026-09-23T23:00:00Z","name":"Coverage report","version":2},` +
				`{"actor":{"id":1,"login":"monalisa"},"body":"# Coverage","commitOid":null,"createdAt":"2026-09-21T23:00:00Z","name":"Coverage","version":1}` +
				`]}` + "\n",
		},
		{
			name:       "--json keeps nulls and exact names",
			opts:       ViewOptions{PullNumber: 142, ArtifactNumber: 7, Exporter: jsonExporter("name", "commitOid", "creator", "createdAt", "updatedAt", "updatedByActor", "versions")},
			artifact:   nulls,
			wantCalls:  []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStdout: `{"commitOid":null,"createdAt":null,"creator":null,"name":"Coverage report","updatedAt":null,"updatedByActor":null,"versions":[]}` + "\n",
		},
		{
			name:      "a pager that fails to start is reported, and the view still prints",
			opts:      ViewOptions{PullNumber: 166, ArtifactNumber: 1},
			tty:       true,
			pager:     brokenPager,
			artifact:  dashboard,
			wantCalls: []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantStdout: heredoc.Doc(`
				Perf dashboard monalisa/monas-cafe#166
				Artifact 1 • embedded_html • commit 1d2e3f4 • monalisa created about 1 hour ago

				<!doctype html>
				<html>
				<body><h1>Perf</h1><p>p95 120ms</p></body>
				</html>

				Edit history
				1  monalisa  about 1 hour ago  1d2e3f4  Current

				View this artifact on GitHub: https://github.com/monalisa/monas-cafe/pull/166/artifacts/1
			`),
			wantStderr: "error starting pager: EOF found when expecting closing quote\n",
		},
		{
			name:        "--web opens the artifact's page",
			opts:        ViewOptions{PullNumber: 142, ArtifactNumber: 7, WebMode: true},
			tty:         true,
			artifact:    coverage,
			wantCalls:   []string{"Get monalisa/monas-cafe#142 artifact 7"},
			wantStderr:  "Opening https://github.com/monalisa/monas-cafe/pull/142/artifacts/7 in your browser.\n",
			wantBrowsed: []string{coveragePage},
		},
		{
			name:        "--web when piped opens the page without a message",
			opts:        ViewOptions{PullNumber: 166, ArtifactNumber: 1, WebMode: true},
			artifact:    dashboard,
			wantCalls:   []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantBrowsed: []string{dashboardPage},
		},
		{
			name:        "--web returns the browser's error",
			opts:        ViewOptions{PullNumber: 166, ArtifactNumber: 1, WebMode: true},
			artifact:    dashboard,
			browseErr:   errors.New("no browser found"),
			wantCalls:   []string{"Get monalisa/monas-cafe#166 artifact 1"},
			wantBrowsed: []string{dashboardPage},
			wantErr:     "no browser found",
		},
		{
			name: "a type this version doesn't know is refused",
			opts: ViewOptions{PullNumber: 142, ArtifactNumber: 8},
			tty:  true,
			artifact: &client.ArtifactWithVersions{
				Artifact: client.Artifact{Number: 8, Type: "link", Name: "Runbook", Body: "https://example.com"},
			},
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 8"},
			wantErr:   `artifact 8 has type "link", which this version of gh pr-artifact doesn't support; upgrade it`,
		},
		{
			name:      "an API error is returned as the API gives it",
			opts:      ViewOptions{PullNumber: 142, ArtifactNumber: 9},
			tty:       true,
			getErr:    errors.New("HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/9)"),
			wantCalls: []string{"Get monalisa/monas-cafe#142 artifact 9"},
			wantErr:   "HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/9)",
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
				GetFunc: func(r ghrepo.Interface, pullNumber int, number int) (*client.ArtifactWithVersions, error) {
					calls = append(calls, fmt.Sprintf("Get %s#%d artifact %d", ghrepo.FullName(r), pullNumber, number))
					return tt.artifact, tt.getErr
				},
			}
			browser := &browserStub{err: tt.browseErr}

			opts := tt.opts
			opts.IO = ios
			opts.BaseRepo = func() (ghrepo.Interface, error) { return ghrepo.New("monalisa", "monas-cafe"), nil }
			opts.Client = func() (client.ArtifactClient, error) { return mock, nil }
			opts.Browser = browser
			opts.Now = func() time.Time { return now }

			err := viewRun(&opts)

			assert.Equal(t, tt.wantCalls, calls)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantStdout, stdout.String())
			assert.Equal(t, tt.wantStderr, stderr.String())
			assert.Equal(t, tt.wantBrowsed, browser.urls)
		})
	}
}
