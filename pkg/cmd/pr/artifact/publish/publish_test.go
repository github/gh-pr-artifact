package publish

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/google/shlex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	headOID  = strings.Repeat("a", 40)
	otherOID = strings.Repeat("b", 40)
)

func TestNewCmdPublish(t *testing.T) {
	empty := ""

	tests := []struct {
		name           string
		args           string
		wantOpts       PublishOptions
		wantAssetPaths []string
		wantRepo       string
		wantErr        string
		wantFlagErr    bool
	}{
		{
			name: "a file",
			args: "12 plan.md",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md"}},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "files keep their order, and a name can follow #",
			args: "12 'docs/plan.md#Implementation plan' notes.md",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources: []source{
					{kind: fromFile, arg: "docs/plan.md", name: "Implementation plan"},
					{kind: fromFile, arg: "notes.md"},
				},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--name names the one file",
			args: "12 plan.md --name 'Implementation plan'",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md", name: "Implementation plan"}},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--body",
			args: "12 --name report --body 'All tests pass.'",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromBodyFlag, name: "report", body: "All tests pass."}},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--body-file - reads standard input later",
			args: "12 --body-file - --name 'Test results'",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromStdin, arg: "-", name: "Test results"}},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--body-file with a path is like a file argument, without splitting at #",
			args: "12 -F 'notes#2.md'",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "notes#2.md", bodyFile: true}},
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--type",
			args: "12 --body '<h1>Results</h1>' --name report --type embedded_html",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromBodyFlag, name: "report", body: "<h1>Results</h1>"}},
				Type:       client.TypeEmbeddedHTML,
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--commit with a full OID",
			args: "12 plan.md --commit " + otherOID,
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md"}},
				CommitOID:  &otherOID,
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "an empty --commit is unassociated",
			args: "12 plan.md --commit ''",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md"}},
				CommitOID:  &empty,
			},
			wantRepo: "OWNER/REPO",
		},
		{
			name: "--attach",
			args: "12 plan.md --attach shot.png",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md"}},
			},
			wantAssetPaths: []string{"shot.png"},
			wantRepo:       "OWNER/REPO",
		},
		{
			name: "--attach with a Markdown document among HTML documents",
			args: "12 coverage.html plan.md --attach shot.png",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources: []source{
					{kind: fromFile, arg: "coverage.html"},
					{kind: fromFile, arg: "plan.md"},
				},
			},
			wantAssetPaths: []string{"shot.png"},
			wantRepo:       "OWNER/REPO",
		},
		{
			name: "a pull request URL names the repository",
			args: "https://github.com/octo/project/pull/12 plan.md",
			wantOpts: PublishOptions{
				PullNumber: 12,
				Sources:    []source{{kind: fromFile, arg: "plan.md"}},
			},
			wantRepo: "octo/project",
		},
		{
			name:    "no pull request",
			args:    "",
			wantErr: "requires at least 1 arg(s), only received 0",
		},
		{
			name:        "a pull request argument that isn't one",
			args:        "twelve plan.md",
			wantErr:     `invalid pull request number or URL: "twelve"`,
			wantFlagErr: true,
		},
		{
			name:        "nothing to publish",
			args:        "12",
			wantErr:     "specify a file, or use `--body` or `--body-file`",
			wantFlagErr: true,
		},
		{
			name:        "an empty --body-file names no file",
			args:        "12 --body-file ''",
			wantErr:     "specify a file, or use `--body` or `--body-file`",
			wantFlagErr: true,
		},
		{
			name:        "--body and --body-file",
			args:        "12 --name report --body text --body-file plan.md",
			wantErr:     "specify only one of `--body` or `--body-file`",
			wantFlagErr: true,
		},
		{
			name:        "files and --body",
			args:        "12 plan.md --name report --body text",
			wantErr:     "specify files or one of `--body` and `--body-file`, not both",
			wantFlagErr: true,
		},
		{
			name:        "--name with several files",
			args:        "12 plan.md notes.md --name report",
			wantErr:     "`--name` can only be used when publishing one artifact",
			wantFlagErr: true,
		},
		{
			name:        "--name with #<name>",
			args:        "12 'plan.md#Plan' --name report",
			wantErr:     "specify the name with `#<name>` or `--name`, not both",
			wantFlagErr: true,
		},
		{
			name:        "a blank --name",
			args:        "12 plan.md --name ''",
			wantErr:     "`--name` cannot be blank",
			wantFlagErr: true,
		},
		{
			name:        "a blank name after #",
			args:        "12 'plan.md#'",
			wantErr:     "artifact name after `#` cannot be blank in \"plan.md#\"",
			wantFlagErr: true,
		},
		{
			name:        "--body needs --name",
			args:        "12 --body text",
			wantErr:     "`--name` is required with `--body` or `--body-file -`",
			wantFlagErr: true,
		},
		{
			name:        "standard input needs --name",
			args:        "12 --body-file -",
			wantErr:     "`--name` is required with `--body` or `--body-file -`",
			wantFlagErr: true,
		},
		{
			name:        "an empty --body",
			args:        "12 --name report --body ''",
			wantErr:     "`--body` cannot be blank",
			wantFlagErr: true,
		},
		{
			name:        "a --body of whitespace",
			args:        "12 --name report --body ' \n'",
			wantErr:     "`--body` cannot be blank",
			wantFlagErr: true,
		},
		{
			name:        "- is only standard input with --body-file",
			args:        "12 -",
			wantErr:     "cannot publish an artifact from `-`; use `--body-file -` to read standard input",
			wantFlagErr: true,
		},
		{
			name:    "a --type gh doesn't know",
			args:    "12 plan.md --type plan",
			wantErr: `invalid argument "plan" for "--type" flag: valid values are {generic|embedded_html}`,
		},
		{
			name:        "a short --commit",
			args:        "12 plan.md --commit abc1234",
			wantErr:     "`--commit` must be a full 40 or 64 character lowercase hex OID",
			wantFlagErr: true,
		},
		{
			name:        "--attach with only HTML documents",
			args:        "12 coverage.html REPORT.HTM --attach shot.png",
			wantErr:     "`--attach` can't be used with HTML artifacts",
			wantFlagErr: true,
		},
		{
			name:        "--attach with --type embedded_html",
			args:        "12 --name report --body '<p>Hi</p>' --type embedded_html --attach shot.png",
			wantErr:     "`--attach` can't be used with HTML artifacts",
			wantFlagErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeTestFile(t, "shot.png", "the bytes")

			ios, stdin, stdout, stderr := iostreams.Test()
			stdin.WriteString("# Results\n")
			f := &factory.Factory{
				IOStreams: ios,
				BaseRepo: func() (ghrepo.Interface, error) {
					return ghrepo.New("OWNER", "REPO"), nil
				},
			}

			var gotOpts *PublishOptions
			cmd := NewCmdPublish(f, func(opts *PublishOptions) error {
				gotOpts = opts
				return nil
			})

			argv, err := shlex.Split(tt.args)
			require.NoError(t, err)
			cmd.SetArgs(argv)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			_, err = cmd.ExecuteC()

			assert.Equal(t, "# Results\n", stdin.String(), "standard input is only read by the run function")
			assert.Equal(t, "", stdout.String())
			assert.Equal(t, "", stderr.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				if tt.wantFlagErr {
					var flagErr *cmdutil.FlagError
					require.ErrorAs(t, err, &flagErr)
				}
				assert.Nil(t, gotOpts)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOpts.PullNumber, gotOpts.PullNumber)
			assert.Equal(t, tt.wantOpts.Sources, gotOpts.Sources)
			assert.Equal(t, tt.wantOpts.Type, gotOpts.Type)
			assert.Equal(t, tt.wantOpts.CommitOID, gotOpts.CommitOID)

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

func TestPublishRun(t *testing.T) {
	apiError := func(status int, message string) error {
		u, err := url.Parse("https://api.github.com/repos/octo/project/pulls/12/artifacts/report")
		require.NoError(t, err)
		return api.HTTPError{HTTPError: &ghAPI.HTTPError{StatusCode: status, Message: message, RequestURL: u}}
	}
	uploaded := func(name, asset string) attachments.UploadStub {
		return attachments.UploadStub{Name: name, Status: 200, Body: fmt.Sprintf(`{"url": "https://github.com/user-attachments/assets/%s"}`, asset)}
	}
	const (
		plan      = "# Plan\n"
		results   = "# Results\n"
		coverage  = "<h1>Coverage</h1>\n"
		firstShot = "# First\n\n![Shot](./shot.png)\n"
		otherShot = "# Second\n\n![Shot](./shot.png)\n"
	)

	tests := []struct {
		name        string
		files       map[string]string
		attach      []string
		uploads     []attachments.UploadStub
		stdin       string
		opts        PublishOptions
		tty         bool
		existing    []string
		pullErr     error
		publishErrs map[string]error
		// wantNoClient is set when the command must fail before creating the
		// client, because nothing is sent until every artifact is read.
		wantNoClient bool
		wantCalls    []string
		wantBodies   []string
		wantStdout   string
		wantStderr   string
		wantErr      string
		wantErrIs    error
	}{
		{
			name:  "files, named after the file or with #<name>",
			files: map[string]string{"plan (1).md": plan, "results.md": results},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan (1).md"},
				{kind: fromFile, arg: "results.md", name: "test-results"},
			}},
			tty: true,
			wantCalls: []string{
				`Publish octo/project#12 generic "plan 1.md" head`,
				`Publish octo/project#12 generic "test-results" head`,
			},
			wantBodies: []string{plan, results},
			wantStdout: "✓ Created artifact 7 (plan 1.md) on octo/project#12\n" +
				"✓ Created artifact 8 (test-results) on octo/project#12\n",
		},
		{
			name:  "piped result lines show the path without #<name>",
			files: map[string]string{"plan (1).md": plan, "results.md": results},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan (1).md"},
				{kind: fromFile, arg: "results.md", name: "test-results"},
			}},
			wantCalls: []string{
				`Publish octo/project#12 generic "plan 1.md" head`,
				`Publish octo/project#12 generic "test-results" head`,
			},
			wantBodies: []string{plan, results},
			wantStdout: "created\t7\tplan 1.md\tplan (1).md\t\n" +
				"created\t8\ttest-results\tresults.md\t\n",
		},
		{
			name:       "an existing artifact is updated",
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "new body"}}},
			tty:        true,
			existing:   []string{"report"},
			wantCalls:  []string{`Publish octo/project#12 generic "report" head`},
			wantBodies: []string{"new body"},
			wantStdout: "✓ Updated artifact 7 (report) on octo/project#12\n",
		},
		{
			name: "an update piped",
			opts: PublishOptions{Sources: []source{
				{kind: fromBodyFlag, name: "report", body: "new body"},
			}},
			existing:   []string{"report"},
			wantCalls:  []string{`Publish octo/project#12 generic "report" head`},
			wantBodies: []string{"new body"},
			wantStdout: "updated\t7\treport\t\t\n",
		},
		{
			name:       "--body-file with a path",
			files:      map[string]string{"notes.md": plan},
			opts:       PublishOptions{Sources: []source{{kind: fromFile, arg: "notes.md", bodyFile: true}}},
			wantCalls:  []string{`Publish octo/project#12 generic "notes.md" head`},
			wantBodies: []string{plan},
			wantStdout: "created\t7\tnotes.md\tnotes.md\t\n",
		},
		{
			name:       "standard input",
			stdin:      results,
			opts:       PublishOptions{Sources: []source{{kind: fromStdin, arg: "-", name: "stdin-report"}}},
			wantCalls:  []string{`Publish octo/project#12 generic "stdin-report" head`},
			wantBodies: []string{results},
			wantStdout: "created\t7\tstdin-report\t-\t\n",
		},
		{
			name:       "--commit associates another commit",
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "body"}}, CommitOID: &otherOID},
			wantCalls:  []string{`Publish octo/project#12 generic "report" ` + otherOID},
			wantBodies: []string{"body"},
			wantStdout: "created\t7\treport\t\t\n",
		},
		{
			name:       "an empty --commit is unassociated",
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "body"}}, CommitOID: new(string)},
			wantCalls:  []string{`Publish octo/project#12 generic "report" unassociated`},
			wantBodies: []string{"body"},
			wantStdout: "created\t7\treport\t\t\n",
		},
		{
			name:  ".html and .htm files are HTML documents",
			files: map[string]string{"Coverage.HTML": coverage, "report.htm": coverage, "plan.md": plan},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "Coverage.HTML"},
				{kind: fromFile, arg: "report.htm"},
				{kind: fromFile, arg: "plan.md"},
			}},
			wantCalls: []string{
				`Publish octo/project#12 embedded_html "Coverage.HTML" head`,
				`Publish octo/project#12 embedded_html "report.htm" head`,
				`Publish octo/project#12 generic "plan.md" head`,
			},
			wantBodies: []string{coverage, coverage, plan},
			wantStdout: "created\t7\tCoverage.HTML\tCoverage.HTML\t\n" +
				"created\t8\treport.htm\treport.htm\t\n" +
				"created\t9\tplan.md\tplan.md\t\n",
		},
		{
			name:  "--type sets the type of every document",
			files: map[string]string{"coverage.html": coverage},
			opts: PublishOptions{
				Sources: []source{{kind: fromFile, arg: "coverage.html"}, {kind: fromBodyFlag, name: "report", body: coverage}},
				Type:    client.TypeGeneric,
			},
			wantCalls: []string{
				`Publish octo/project#12 generic "coverage.html" head`,
				`Publish octo/project#12 generic "report" head`,
			},
			wantBodies: []string{coverage, coverage},
			wantStdout: "created\t7\tcoverage.html\tcoverage.html\t\n" +
				"created\t8\treport\t\t\n",
		},
		{
			name:  "two artifacts with one name are refused before any request",
			files: map[string]string{"plan.md": plan, "docs/plan.md": plan},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan.md"},
				{kind: fromFile, arg: "docs/plan.md"},
			}},
			wantNoClient: true,
			wantErr:      "multiple artifacts use name \"plan.md\"; choose distinct names with `#<name>`",
		},
		{
			name:  "a file that can't be used is refused before any request",
			files: map[string]string{"plan.md": plan, "empty.md": " \n"},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan.md"},
				{kind: fromFile, arg: "empty.md"},
			}},
			wantNoClient: true,
			wantErr:      "failed to read artifact content from empty.md: file is empty",
		},
		{
			name:    "a failed pull request lookup",
			opts:    PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "body"}}},
			pullErr: apiError(404, "Not Found"),
			wantErr: "HTTP 404: Not Found (https://api.github.com/repos/octo/project/pulls/12/artifacts/report)",
		},
		{
			name:  "a failed publish doesn't stop the others",
			files: map[string]string{"plan.md": plan, "results.md": results},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan.md"},
				{kind: fromFile, arg: "results.md"},
			}},
			tty:         true,
			publishErrs: map[string]error{"plan.md": apiError(422, "Artifact type cannot be changed")},
			wantCalls: []string{
				`Publish octo/project#12 generic "plan.md" head`,
				`Publish octo/project#12 generic "results.md" head`,
			},
			wantBodies: []string{plan, results},
			wantStdout: "✓ Created artifact 7 (results.md) on octo/project#12\n",
			wantStderr: "X Failed to publish artifact from plan.md: Artifact type cannot be changed\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:        "a failed publish piped",
			opts:        PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "body"}}},
			publishErrs: map[string]error{"report": apiError(422, "Artifact type cannot be changed")},
			wantCalls:   []string{`Publish octo/project#12 generic "report" head`},
			wantBodies:  []string{"body"},
			wantStdout:  "failed\t\treport\t\tArtifact type cannot be changed\n",
			wantErrIs:   cmdutil.SilentError,
		},
		{
			name:    "a file shared by several documents uploads once",
			files:   map[string]string{"first.md": firstShot, "second.md": otherShot},
			attach:  []string{"shot.png"},
			uploads: []attachments.UploadStub{uploaded("shot.png", "AAA")},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "first.md"},
				{kind: fromFile, arg: "second.md"},
			}},
			wantCalls: []string{
				`Publish octo/project#12 generic "first.md" head`,
				`Publish octo/project#12 generic "second.md" head`,
			},
			wantBodies: []string{
				"# First\n\n![Shot](https://github.com/user-attachments/assets/AAA)\n",
				"# Second\n\n![Shot](https://github.com/user-attachments/assets/AAA)\n",
			},
			wantStdout: "created\t7\tfirst.md\tfirst.md\t\n" +
				"created\t8\tsecond.md\tsecond.md\t\n",
		},
		{
			name:    "an unreferenced file is appended to the one Markdown document, not the HTML one",
			files:   map[string]string{"coverage.html": coverage, "plan.md": plan},
			attach:  []string{"shot.png"},
			uploads: []attachments.UploadStub{uploaded("shot.png", "AAA")},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "coverage.html"},
				{kind: fromFile, arg: "plan.md"},
			}},
			wantCalls: []string{
				`Publish octo/project#12 embedded_html "coverage.html" head`,
				`Publish octo/project#12 generic "plan.md" head`,
			},
			wantBodies: []string{coverage, "# Plan\n\n![shot](https://github.com/user-attachments/assets/AAA)"},
			wantStdout: "created\t7\tcoverage.html\tcoverage.html\t\n" +
				"created\t8\tplan.md\tplan.md\t\n",
		},
		{
			name:   "an unreferenced file with several documents is refused before uploading",
			files:  map[string]string{"plan.md": plan, "results.md": results},
			attach: []string{"shot.png"},
			opts: PublishOptions{Sources: []source{
				{kind: fromFile, arg: "plan.md"},
				{kind: fromFile, arg: "results.md"},
			}},
			wantErr: "no file references ./shot.png; reference it in a file, or attach it when publishing a single artifact",
		},
		{
			name:   "a document is published with the files that uploaded before a failure",
			attach: []string{"before.png", "after.png"},
			uploads: []attachments.UploadStub{
				uploaded("before.png", "AAA"),
				{Name: "after.png", Status: 429, Body: `{"message": "Too Many Requests"}`},
			},
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "Results"}}},
			wantCalls:  []string{`Publish octo/project#12 generic "report" head`},
			wantBodies: []string{"Results\n\n![before](https://github.com/user-attachments/assets/AAA)"},
			wantStdout: "created\t7\treport\t\tcould not upload ./after.png: rate limited; wait and try again\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:   "a partly attached document in a terminal",
			attach: []string{"before.png", "after.png"},
			uploads: []attachments.UploadStub{
				uploaded("before.png", "AAA"),
				{Name: "after.png", Status: 429, Body: `{"message": "Too Many Requests"}`},
			},
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "Results"}}},
			tty:        true,
			wantCalls:  []string{`Publish octo/project#12 generic "report" head`},
			wantBodies: []string{"Results\n\n![before](https://github.com/user-attachments/assets/AAA)"},
			wantStderr: "! Created artifact 7 (report) on octo/project#12, but could not upload ./after.png: rate limited; wait and try again\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "a document is not published when its first file fails to upload",
			attach:     []string{"shot.png"},
			uploads:    []attachments.UploadStub{{Name: "shot.png", Status: 404, Body: `{"message": "Not Found"}`}},
			opts:       PublishOptions{Sources: []source{{kind: fromBodyFlag, name: "report", body: "Results"}}},
			wantStdout: "failed\t\treport\t\tcould not upload ./shot.png: attaching files requires write access to the repository\n",
			wantErrIs:  cmdutil.SilentError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := ghrepo.New("octo", "project")
			t.Setenv("GITHUB_ACTIONS", "")
			t.Setenv("CODESPACES", "")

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
			ios.SetStdinTTY(false)
			ios.SetStdoutTTY(tt.tty)
			ios.SetStderrTTY(tt.tty)
			stdin.WriteString(tt.stdin)

			var calls []string
			lastNumber := 6
			mock := &client.ArtifactClientMock{
				PullRequestFunc: func(r ghrepo.Interface, number int) (*client.PullRequest, error) {
					if tt.pullErr != nil {
						return nil, tt.pullErr
					}
					return &client.PullRequest{Number: number, RepositoryID: 1234, HeadOID: headOID}, nil
				},
				PublishFunc: func(r ghrepo.Interface, pullNumber int, artifactType, name, body, commitOID string) (*client.Artifact, bool, error) {
					commit := commitOID
					switch commitOID {
					case headOID:
						commit = "head"
					case "":
						commit = "unassociated"
					}
					calls = append(calls, fmt.Sprintf("Publish %s#%d %s %q %s", ghrepo.FullName(r), pullNumber, artifactType, name, commit))
					if err := tt.publishErrs[name]; err != nil {
						return nil, false, err
					}
					lastNumber++
					created := !slices.Contains(tt.existing, name)
					return &client.Artifact{Number: lastNumber, Type: artifactType, Name: name, Body: body}, created, nil
				},
			}

			clientCreated := false
			opts.PullNumber = 12
			opts.IO = ios
			opts.BaseRepo = func() (ghrepo.Interface, error) { return repo, nil }
			opts.Client = func() (client.ArtifactClient, error) {
				clientCreated = true
				return mock, nil
			}
			opts.HttpClient = func() (*http.Client, error) { return &http.Client{Transport: reg}, nil }

			err := publishRun(&opts)

			var bodies []string
			for _, call := range mock.PublishCalls() {
				bodies = append(bodies, call.Body)
			}
			assert.Equal(t, tt.wantBodies, bodies)
			switch {
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
			case tt.wantErr != "":
				require.EqualError(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCalls, calls)
			assert.Equal(t, !tt.wantNoClient, clientCreated)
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
