package edit

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/httpmock"
	"github.com/cli/cli/v2/pkg/iostreams"
	ghAPI "github.com/cli/go-gh/v2/pkg/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/shared"
	"github.com/google/shlex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	headOID  = strings.Repeat("a", 40)
	otherOID = strings.Repeat("b", 40)
)

func TestNewCmdEdit(t *testing.T) {
	const restoreConflict = "the `--restore-version` flag is not supported with `--body`, `--body-file`, `--attach`, or `--commit`"
	const nothingToChange = "specify at least one of `--body`, `--body-file`, `--attach`, `--commit`, or `--restore-version`"

	tests := []struct {
		name           string
		args           string
		ghRepo         string
		wantOpts       EditOptions
		wantAssetPaths []string
		wantRepo       string
		wantErr        string
		wantFlagErr    bool
	}{
		{
			name:     "--body",
			args:     "123 7 --body 'New content'",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, Body: new("New content")},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "-F is --body-file, and - reads standard input later",
			args:     "123 7 -F -",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, BodyFile: "-"},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "an artifact name",
			args:     "123 test-results --body-file report.md",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Name: "test-results"}, BodyFile: "report.md"},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "--commit",
			args:     "123 7 --commit " + otherOID,
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, CommitOID: new(otherOID)},
			wantRepo: "OWNER/REPO",
		},
		{
			name:           "--attach on its own",
			args:           "123 7 --attach shot.png",
			wantOpts:       EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}},
			wantAssetPaths: []string{"shot.png"},
			wantRepo:       "OWNER/REPO",
		},
		{
			name:     "--restore-version",
			args:     "123 7 --restore-version 2",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, RestoreVersion: 2},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "an empty --body-file names no file, so it goes with --restore-version",
			args:     "123 7 --restore-version 2 --body-file ''",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, RestoreVersion: 2},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "a pull request URL names the repository",
			args:     "https://github.com/monalisa/monas-cafe/pull/123 7 --body x",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, Body: new("x")},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:     "an artifact URL names the repository, pull request and number",
			args:     "https://github.com/monalisa/monas-cafe/pull/123/artifacts/7 --body x",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, Body: new("x")},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:     "-R selects the repository",
			args:     "123 7 --body x -R monalisa/monas-cafe",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, Body: new("x")},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:     "GH_REPO selects the repository",
			args:     "123 7 --body x",
			ghRepo:   "monalisa/monas-cafe",
			wantOpts: EditOptions{PullNumber: 123, Artifact: shared.Identifier{Number: 7}, Body: new("x")},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:        "no arguments",
			args:        "--body x",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "a pull request alone names no artifact",
			args:        "123 --body x",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "three arguments",
			args:        "123 7 8 --body x",
			wantErr:     "too many arguments",
			wantFlagErr: true,
		},
		{
			name:        "artifact number 0",
			args:        "123 0 --body x",
			wantErr:     `invalid artifact number: "0"`,
			wantFlagErr: true,
		},
		{
			name:        "nothing to change",
			args:        "123 7",
			wantErr:     nothingToChange,
			wantFlagErr: true,
		},
		{
			name:        "an empty --body-file names no file",
			args:        "123 7 --body-file ''",
			wantErr:     nothingToChange,
			wantFlagErr: true,
		},
		{
			name:    "--name is not an edit flag",
			args:    "123 7 --name 'new name'",
			wantErr: "unknown flag: --name",
		},
		{
			name:        "--body and --body-file",
			args:        "123 7 --body x --body-file report.md",
			wantErr:     "specify only one of `--body` or `--body-file`",
			wantFlagErr: true,
		},
		{
			name:        "a blank --body",
			args:        "123 7 --body ' \n'",
			wantErr:     "`--body` cannot be blank",
			wantFlagErr: true,
		},
		{
			name:        "a blank --commit",
			args:        "123 7 --commit ''",
			wantErr:     "`--commit` cannot be blank; the API can't remove a commit association",
			wantFlagErr: true,
		},
		{
			name:        "an abbreviated --commit",
			args:        "123 7 --commit abc1234",
			wantErr:     "`--commit` must be a full 40 or 64 character lowercase hex OID",
			wantFlagErr: true,
		},
		{
			name:        "--restore-version 0",
			args:        "123 7 --restore-version 0",
			wantErr:     "invalid version: 0",
			wantFlagErr: true,
		},
		{
			name:        "a negative --restore-version",
			args:        "123 7 --restore-version -1",
			wantErr:     "invalid version: -1",
			wantFlagErr: true,
		},
		{
			name:        "--restore-version with --body",
			args:        "123 7 --restore-version 1 --body x",
			wantErr:     restoreConflict,
			wantFlagErr: true,
		},
		{
			name:        "--restore-version with --body-file",
			args:        "123 7 --restore-version 1 --body-file report.md",
			wantErr:     restoreConflict,
			wantFlagErr: true,
		},
		{
			name:        "--restore-version with --attach",
			args:        "123 7 --restore-version 1 --attach shot.png",
			wantErr:     restoreConflict,
			wantFlagErr: true,
		},
		{
			name:        "--restore-version with --commit",
			args:        "123 7 --restore-version 1 --commit " + otherOID,
			wantErr:     restoreConflict,
			wantFlagErr: true,
		},
		{
			name:        "--restore-version 0 with --body",
			args:        "123 7 --restore-version 0 --body x",
			wantErr:     restoreConflict,
			wantFlagErr: true,
		},
		{
			name:    "--attach with a file it can't upload",
			args:    "123 7 --attach report.md",
			wantErr: "report.md is not a supported file type (supported: png, jpg, jpeg, gif, webp, svg, mp4, mov, webm)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeTestFile(t, "report.md", "# Report\n")
			writeTestFile(t, "shot.png", "image")

			t.Setenv("GH_REPO", tt.ghRepo)
			ios, stdin, stdout, stderr := iostreams.Test()
			stdin.WriteString("# Report\n")
			f := &factory.Factory{
				IOStreams: ios,
				BaseRepo: func() (ghrepo.Interface, error) {
					return ghrepo.New("OWNER", "REPO"), nil
				},
			}

			var gotOpts *EditOptions
			cmd := NewCmdEdit(f, func(opts *EditOptions) error {
				gotOpts = opts
				return nil
			})
			factory.EnableRepoOverride(cmd, f)

			argv, err := shlex.Split(tt.args)
			require.NoError(t, err)
			cmd.SetArgs(argv)
			cmd.SetIn(&bytes.Buffer{})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			_, err = cmd.ExecuteC()

			assert.Equal(t, "# Report\n", stdin.String(), "standard input is only read by the run function")
			assert.Equal(t, "", stdout.String())
			assert.Equal(t, "", stderr.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				var flagErr *cmdutil.FlagError
				assert.Equal(t, tt.wantFlagErr, errors.As(err, &flagErr), "is a flag error")
				assert.Nil(t, gotOpts)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOpts.PullNumber, gotOpts.PullNumber)
			assert.Equal(t, tt.wantOpts.Artifact, gotOpts.Artifact)
			assert.Equal(t, tt.wantOpts.Body, gotOpts.Body)
			assert.Equal(t, tt.wantOpts.BodyFile, gotOpts.BodyFile)
			assert.Equal(t, tt.wantOpts.CommitOID, gotOpts.CommitOID)
			assert.Equal(t, tt.wantOpts.RestoreVersion, gotOpts.RestoreVersion)

			var assetPaths []string
			for _, a := range gotOpts.Assets {
				assetPaths = append(assetPaths, a.Path())
			}
			assert.Equal(t, tt.wantAssetPaths, assetPaths)

			repo, err := gotOpts.BaseRepo()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, ghrepo.FullName(repo))
		})
	}
}

func TestEditRun(t *testing.T) {
	apiError := func(status int, message string) error {
		u, err := url.Parse("https://api.github.com/repos/monalisa/monas-cafe/pulls/123/artifacts/7")
		require.NoError(t, err)
		return api.HTTPError{HTTPError: &ghAPI.HTTPError{StatusCode: status, Message: message, RequestURL: u}}
	}
	const (
		shotURL    = "https://github.com/user-attachments/assets/shot"
		shotUpload = `{"url": "` + shotURL + `"}`
	)
	me := &client.Actor{ID: 1, Login: "monalisa"}
	someoneElse := &client.Actor{ID: 2, Login: "hubot"}
	report := client.Artifact{Number: 7, Type: client.TypeGeneric, Name: "report", Body: "old body", CommitOID: headOID, Creator: me}
	htmlReport := client.Artifact{Number: 7, Type: client.TypeEmbeddedHTML, Name: "report", Body: "<p>old</p>", Creator: me}
	unknownType := client.Artifact{Number: 7, Type: "mermaid", Name: "report", Body: "old body", Creator: me}
	// Newest first: version 2 is the current one.
	reportVersions := []client.Version{
		{Version: 2, Name: "report", Body: "old body", CommitOID: headOID},
		{Version: 1, Name: "report", Body: "first body", CommitOID: otherOID},
	}
	// Version 1 has the current body and no commit, which the API can't
	// restore, so the artifact already matches it.
	unassociatedVersions := []client.Version{
		{Version: 2, Name: "report", Body: "old body", CommitOID: headOID},
		{Version: 1, Name: "report", Body: "old body"},
	}
	// Two artifacts named report: someone else's, number 8, and the caller's.
	sameNames := []client.Artifact{
		{Number: 8, Type: client.TypeGeneric, Name: "report", Creator: someoneElse},
		report,
	}

	tests := []struct {
		name    string
		files   map[string]string
		stdin   string
		attach  []string
		uploads []attachments.UploadStub
		opts    EditOptions
		// artifact is what Get returns, with versions as its edit history,
		// and what Update saves onto.
		artifact  client.Artifact
		versions  []client.Version
		list      []client.Artifact
		tty       bool
		userErr   error
		getErr    error
		updateErr error
		wantCalls []string
		// wantBody and wantCommit are what Update sent, where nil keeps the
		// current value.
		wantBody   *string
		wantCommit *string
		wantStdout string
		wantStderr string
		wantErr    string
		wantErrIs  error
	}{
		{
			name:       "--body replaces the content of an artifact by number",
			opts:       EditOptions{Body: new("replacement")},
			artifact:   report,
			tty:        true,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("replacement"),
			wantStdout: "✓ Updated artifact 7 (report) on monalisa/monas-cafe#123\n",
		},
		{
			name:       "piped, an update is a result line",
			opts:       EditOptions{Body: new("replacement")},
			artifact:   report,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("replacement"),
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:       "--body-file is read, and named on the result line",
			files:      map[string]string{"report.md": "# From a file\n"},
			opts:       EditOptions{BodyFile: "report.md"},
			artifact:   report,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("# From a file\n"),
			wantStdout: "updated\t7\treport\treport.md\t\n",
		},
		{
			name:       "--body-file - reads standard input",
			stdin:      "# From stdin\n",
			opts:       EditOptions{BodyFile: "-"},
			artifact:   report,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("# From stdin\n"),
			wantStdout: "updated\t7\treport\t-\t\n",
		},
		{
			name:     "an empty --body-file fails before any request",
			files:    map[string]string{"report.md": " \n"},
			opts:     EditOptions{BodyFile: "report.md"},
			artifact: report,
			wantErr:  "failed to read new content for artifact 7 from report.md: file is empty",
		},
		{
			name:       "--commit changes the association and keeps the content",
			opts:       EditOptions{CommitOID: new(otherOID)},
			artifact:   report,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantCommit: new(otherOID),
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:       "--attach alone appends to the current content",
			attach:     []string{"shot.png"},
			uploads:    []attachments.UploadStub{{Name: "shot.png", Status: 200, Body: shotUpload}},
			artifact:   report,
			wantCalls:  []string{"Get 7", "PullRequest 123", "Update 7"},
			wantBody:   new("old body\n\n![shot](" + shotURL + ")"),
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:       "--attach appends to --body",
			attach:     []string{"shot.png"},
			uploads:    []attachments.UploadStub{{Name: "shot.png", Status: 200, Body: shotUpload}},
			opts:       EditOptions{Body: new("replacement")},
			artifact:   report,
			wantCalls:  []string{"Get 7", "PullRequest 123", "Update 7"},
			wantBody:   new("replacement\n\n![shot](" + shotURL + ")"),
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:      "--attach is refused for an HTML artifact before any upload",
			attach:    []string{"shot.png"},
			artifact:  htmlReport,
			wantCalls: []string{"Get 7"},
			wantErr:   "`--attach` can't be used with HTML artifacts",
		},
		{
			name:       "an --attach file that doesn't upload saves nothing",
			attach:     []string{"shot.png"},
			uploads:    []attachments.UploadStub{{Name: "shot.png", Status: 404, Body: `{"message": "Not Found"}`}},
			artifact:   report,
			tty:        true,
			wantCalls:  []string{"Get 7", "PullRequest 123"},
			wantStderr: "X Failed to update artifact 7: could not upload ./shot.png: attaching files requires write access to the repository\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:      "a type gh doesn't know is refused before anything is saved",
			opts:      EditOptions{Body: new("replacement")},
			artifact:  unknownType,
			wantCalls: []string{"Get 7"},
			wantErr:   `artifact 7 has type "mermaid", which this version of gh pr-artifact doesn't support; upgrade it`,
		},
		{
			name:       "a missing artifact is its failure line",
			opts:       EditOptions{Body: new("replacement")},
			artifact:   report,
			getErr:     apiError(404, "Not Found"),
			wantCalls:  []string{"Get 7"},
			wantStdout: "failed\t7\t\t\tNot Found\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "a failed update is the artifact's failure line",
			opts:       EditOptions{Body: new("replacement")},
			artifact:   report,
			tty:        true,
			updateErr:  apiError(422, "Validation Failed"),
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("replacement"),
			wantStderr: "X Failed to update artifact 7: Validation Failed\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "a name goes straight to the update",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, Body: new("replacement")},
			artifact:   report,
			tty:        true,
			userErr:    apiError(500, "the caller isn't needed"),
			wantCalls:  []string{"Update report"},
			wantBody:   new("replacement"),
			wantStdout: "✓ Updated artifact 7 (report) on monalisa/monas-cafe#123\n",
		},
		{
			name:       "piped, a failed update by name is a failure line with the name",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, Body: new("replacement")},
			artifact:   report,
			updateErr:  apiError(404, "Not Found"),
			wantCalls:  []string{"Update report"},
			wantBody:   new("replacement"),
			wantStdout: "failed\t\treport\t\tNot Found\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "--attach by name looks up the caller's artifact",
			attach:     []string{"shot.png"},
			uploads:    []attachments.UploadStub{{Name: "shot.png", Status: 200, Body: shotUpload}},
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}},
			artifact:   report,
			list:       sameNames,
			wantCalls:  []string{"CurrentUser", "List all", "Get 7", "PullRequest 123", "Update 7"},
			wantBody:   new("old body\n\n![shot](" + shotURL + ")"),
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:       "--restore-version by name looks up the caller's artifact",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, RestoreVersion: 1},
			artifact:   report,
			versions:   reportVersions,
			list:       sameNames,
			wantCalls:  []string{"CurrentUser", "List all", "Get 7", "Update 7"},
			wantBody:   new("first body"),
			wantCommit: new(otherOID),
			wantStdout: "restored\t7\treport\t\t\n",
		},
		{
			name:       "a name the caller has no artifact with",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, RestoreVersion: 1},
			list:       sameNames[:1],
			wantCalls:  []string{"CurrentUser", "List all"},
			wantStdout: "failed\t\treport\t\tyou have no artifact named \"report\"\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "a name the caller has more than one artifact with",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, RestoreVersion: 1},
			list:       []client.Artifact{report, {Number: 9, Name: "report", Creator: me}},
			wantCalls:  []string{"CurrentUser", "List all"},
			wantStdout: "failed\t\treport\t\tmultiple artifacts match name \"report\" and creator; use an artifact number\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "a caller gh can't identify",
			opts:       EditOptions{Artifact: shared.Identifier{Name: "report"}, RestoreVersion: 1},
			tty:        true,
			userErr:    apiError(401, "Bad credentials"),
			wantCalls:  []string{"CurrentUser"},
			wantStderr: "X Failed to restore artifact \"report\": could not identify the authenticated artifact owner: HTTP 401: Bad credentials (https://api.github.com/repos/monalisa/monas-cafe/pulls/123/artifacts/7)\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "--restore-version restores an earlier body and commit",
			opts:       EditOptions{RestoreVersion: 1},
			artifact:   report,
			versions:   reportVersions,
			tty:        true,
			wantCalls:  []string{"Get 7", "Update 7"},
			wantBody:   new("first body"),
			wantCommit: new(otherOID),
			wantStdout: "✓ Restored artifact 7 (report) to version 1 on monalisa/monas-cafe#123\n",
		},
		{
			name:       "--restore-version of the current version saves nothing",
			opts:       EditOptions{RestoreVersion: 2},
			artifact:   report,
			versions:   reportVersions,
			wantCalls:  []string{"Get 7"},
			wantStdout: "skipped\t7\treport\t\talready matches version 2\n",
		},
		{
			name:       "a version without a commit matches on its body alone",
			opts:       EditOptions{RestoreVersion: 1},
			artifact:   report,
			versions:   unassociatedVersions,
			tty:        true,
			wantCalls:  []string{"Get 7"},
			wantStderr: "! Artifact 7 (report) on monalisa/monas-cafe#123 already matches version 1\n",
		},
		{
			name:      "--restore-version of a version that doesn't exist",
			opts:      EditOptions{RestoreVersion: 99},
			artifact:  report,
			versions:  reportVersions,
			wantCalls: []string{"Get 7"},
			wantErr:   "version 99 not found for artifact 7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", "")
			t.Setenv("CODESPACES", "")
			repo := ghrepo.New("monalisa", "monas-cafe")

			// NewTestAssets moves into a new temporary directory, so it runs
			// before anything else is written there.
			opts := tt.opts
			if len(tt.attach) > 0 {
				opts.Assets = attachments.NewTestAssets(t, tt.attach...)
			} else {
				t.Chdir(t.TempDir())
			}
			for path, content := range tt.files {
				writeTestFile(t, path, content)
			}

			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			for _, u := range tt.uploads {
				attachments.StubUpload(reg, 1234, u.Name, u.Status, u.Body)
			}

			ios, stdin, stdout, stderr := iostreams.Test()
			ios.SetStdoutTTY(tt.tty)
			ios.SetStderrTTY(tt.tty)
			stdin.WriteString(tt.stdin)

			var calls []string
			mock := &client.ArtifactClientMock{
				PullRequestFunc: func(_ ghrepo.Interface, number int) (*client.PullRequest, error) {
					calls = append(calls, fmt.Sprintf("PullRequest %d", number))
					return &client.PullRequest{Number: number, RepositoryID: 1234, HeadOID: headOID}, nil
				},
				CurrentUserFunc: func(ghrepo.Interface) (*client.Actor, error) {
					calls = append(calls, "CurrentUser")
					if tt.userErr != nil {
						return nil, tt.userErr
					}
					return me, nil
				},
				ListFunc: func(_ ghrepo.Interface, _ int, commitOID string, _ int) ([]client.Artifact, error) {
					calls = append(calls, "List "+commitOID)
					return tt.list, nil
				},
				GetFunc: func(_ ghrepo.Interface, _ int, number int) (*client.ArtifactWithVersions, error) {
					calls = append(calls, fmt.Sprintf("Get %d", number))
					if tt.getErr != nil {
						return nil, tt.getErr
					}
					return &client.ArtifactWithVersions{Artifact: tt.artifact, Versions: tt.versions}, nil
				},
				UpdateFunc: func(_ ghrepo.Interface, _ int, identifier string, body, commitOID *string) (*client.Artifact, error) {
					calls = append(calls, "Update "+identifier)
					if tt.updateErr != nil {
						return nil, tt.updateErr
					}
					updated := tt.artifact
					if body != nil {
						updated.Body = *body
					}
					if commitOID != nil {
						updated.CommitOID = *commitOID
					}
					return &updated, nil
				},
			}

			opts.IO = ios
			opts.PullNumber = 123
			if opts.Artifact == (shared.Identifier{}) {
				opts.Artifact = shared.Identifier{Number: 7}
			}
			opts.BaseRepo = func() (ghrepo.Interface, error) { return repo, nil }
			opts.Client = func() (client.ArtifactClient, error) { return mock, nil }
			opts.HttpClient = func() (*http.Client, error) { return &http.Client{Transport: reg}, nil }

			err := editRun(&opts)

			assert.Equal(t, tt.wantCalls, calls)
			if updates := mock.UpdateCalls(); len(updates) > 0 {
				assert.Equal(t, tt.wantBody, updates[0].Body, "the body sent")
				assert.Equal(t, tt.wantCommit, updates[0].CommitOID, "the commit sent")
			}
			if opts.BodyFile != "-" {
				assert.Equal(t, tt.stdin, stdin.String(), "standard input is only read with --body-file -")
			}
			switch {
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
			case tt.wantErr != "":
				require.EqualError(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantStdout, stdout.String())
			assert.Equal(t, tt.wantStderr, stderr.String())
		})
	}
}

// writeTestFile creates a file in the working directory, with any missing
// parent directories.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}
