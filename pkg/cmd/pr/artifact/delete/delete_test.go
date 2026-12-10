package delete

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/iostreams"
	ghAPI "github.com/cli/go-gh/v2/pkg/api"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/shared"
	"github.com/google/shlex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCmdDelete(t *testing.T) {
	tests := []struct {
		name        string
		args        string
		tty         bool
		ghRepo      string
		wantOpts    DeleteOptions
		wantRepo    string
		wantErr     string
		wantFlagErr bool
	}{
		{
			name:     "a pull request and an artifact number",
			args:     "123 7",
			tty:      true,
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 7}}},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "numbers and names keep their order",
			args:     "123 8 'test results' 7",
			tty:      true,
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 8}, {Name: "test results"}, {Number: 7}}},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "--yes without a terminal",
			args:     "123 7 --yes",
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 7}}, Confirmed: true},
			wantRepo: "OWNER/REPO",
		},
		{
			name:     "artifact URLs name the repository, pull request and numbers",
			args:     "https://github.com/monalisa/monas-cafe/pull/123/artifacts/8 https://github.com/monalisa/monas-cafe/pull/123/artifacts/7 --yes",
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 8}, {Number: 7}}, Confirmed: true},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:     "-R selects the repository",
			args:     "123 7 --yes -R monalisa/monas-cafe",
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 7}}, Confirmed: true},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:     "GH_REPO selects the repository",
			args:     "123 7 --yes",
			ghRepo:   "monalisa/monas-cafe",
			wantOpts: DeleteOptions{PullNumber: 123, Artifacts: []shared.Identifier{{Number: 7}}, Confirmed: true},
			wantRepo: "monalisa/monas-cafe",
		},
		{
			name:        "no terminal and no --yes",
			args:        "123 7",
			wantErr:     "--yes required when not running interactively",
			wantFlagErr: true,
		},
		{
			name:        "no arguments",
			args:        "--yes",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "a pull request alone names no artifact",
			args:        "123 --yes",
			wantErr:     "artifact number or URL is required",
			wantFlagErr: true,
		},
		{
			name:        "artifact number 0",
			args:        "123 0 --yes",
			wantErr:     `invalid artifact number: "0"`,
			wantFlagErr: true,
		},
		{
			name:        "a repeated artifact number fails before --yes is required",
			args:        "123 7 7",
			wantErr:     "duplicate artifact number: 7",
			wantFlagErr: true,
		},
		{
			name:        "a repeated artifact name",
			args:        "123 report report --yes",
			wantErr:     `duplicate artifact name: "report"`,
			wantFlagErr: true,
		},
		{
			name:        "artifact URLs on different pull requests",
			args:        "https://github.com/monalisa/monas-cafe/pull/123/artifacts/7 https://github.com/monalisa/monas-cafe/pull/124/artifacts/8 --yes",
			wantErr:     "artifact URLs must all be on the same pull request",
			wantFlagErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GH_REPO", tt.ghRepo)
			ios, _, stdout, stderr := iostreams.Test()
			ios.SetStdinTTY(tt.tty)
			ios.SetStdoutTTY(tt.tty)
			ios.SetStderrTTY(tt.tty)
			f := &factory.Factory{
				IOStreams: ios,
				BaseRepo: func() (ghrepo.Interface, error) {
					return ghrepo.New("OWNER", "REPO"), nil
				},
			}

			var gotOpts *DeleteOptions
			cmd := NewCmdDelete(f, func(opts *DeleteOptions) error {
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
			assert.Equal(t, tt.wantOpts.Artifacts, gotOpts.Artifacts)
			assert.Equal(t, tt.wantOpts.Confirmed, gotOpts.Confirmed)

			repo, err := gotOpts.BaseRepo()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, ghrepo.FullName(repo))
		})
	}
}

// prompterStub answers the confirmation prompt and records what it asked.
type prompterStub struct {
	confirm bool
	err     error
	prompts []string
}

func (p *prompterStub) Confirm(prompt string, defaultValue bool) (bool, error) {
	p.prompts = append(p.prompts, prompt)
	if defaultValue {
		return false, errors.New("the prompt must default to No")
	}
	return p.confirm, p.err
}

func TestDeleteRun(t *testing.T) {
	apiError := func(status int, message string) error {
		u, err := url.Parse("https://api.github.com/repos/monalisa/monas-cafe/pulls/123/artifacts")
		require.NoError(t, err)
		return api.HTTPError{HTTPError: &ghAPI.HTTPError{StatusCode: status, Message: message, RequestURL: u}}
	}
	// The artifacts on the pull request, by number. Get answers 404 for any
	// other number.
	artifacts := map[int]string{7: "report", 8: "plan"}
	numbers := func(n ...int) []shared.Identifier {
		ids := make([]shared.Identifier, 0, len(n))
		for _, number := range n {
			ids = append(ids, shared.Identifier{Number: number})
		}
		return ids
	}

	tests := []struct {
		name       string
		artifacts  []shared.Identifier
		confirmed  bool
		tty        bool
		confirm    bool
		promptErr  error
		deleteErrs map[string]error
		wantCalls  []string
		wantPrompt string
		wantStdout string
		wantStderr string
		wantErr    string
		wantErrIs  error
	}{
		{
			name:       "--yes deletes every artifact, looking up each number first",
			artifacts:  numbers(7, 8),
			confirmed:  true,
			tty:        true,
			wantCalls:  []string{"Get 7", "Get 8", "Delete 7", "Delete 8"},
			wantStderr: "✓ Deleted artifact 7 (report) from monalisa/monas-cafe#123\n✓ Deleted artifact 8 (plan) from monalisa/monas-cafe#123\n",
		},
		{
			name:      "piped, a deletion prints nothing",
			artifacts: numbers(7, 8),
			confirmed: true,
			wantCalls: []string{"Get 7", "Get 8", "Delete 7", "Delete 8"},
		},
		{
			name:       "a name isn't looked up",
			artifacts:  []shared.Identifier{{Name: "test results"}, {Number: 7}},
			confirmed:  true,
			tty:        true,
			wantCalls:  []string{"Get 7", "Delete test results", "Delete 7"},
			wantStderr: "✓ Deleted artifact \"test results\" from monalisa/monas-cafe#123\n✓ Deleted artifact 7 (report) from monalisa/monas-cafe#123\n",
		},
		{
			name:       "confirmed, the prompt names every artifact",
			artifacts:  numbers(7, 8),
			tty:        true,
			confirm:    true,
			wantCalls:  []string{"Get 7", "Get 8", "Delete 7", "Delete 8"},
			wantPrompt: "Delete artifacts 7 (report) and 8 (plan) from monalisa/monas-cafe#123?",
			wantStdout: "! Deleted artifacts cannot be recovered.\n",
			wantStderr: "✓ Deleted artifact 7 (report) from monalisa/monas-cafe#123\n✓ Deleted artifact 8 (plan) from monalisa/monas-cafe#123\n",
		},
		{
			name:       "the prompt for one artifact",
			artifacts:  []shared.Identifier{{Name: "notes"}},
			tty:        true,
			confirm:    true,
			wantCalls:  []string{"Delete notes"},
			wantPrompt: "Delete artifact \"notes\" from monalisa/monas-cafe#123?",
			wantStdout: "! Deleted artifacts cannot be recovered.\n",
			wantStderr: "✓ Deleted artifact \"notes\" from monalisa/monas-cafe#123\n",
		},
		{
			name:       "the prompt for three artifacts",
			artifacts:  []shared.Identifier{{Number: 7}, {Number: 8}, {Name: "notes"}},
			tty:        true,
			wantCalls:  []string{"Get 7", "Get 8"},
			wantPrompt: "Delete artifacts 7 (report), 8 (plan), and \"notes\" from monalisa/monas-cafe#123?",
			wantStdout: "! Deleted artifacts cannot be recovered.\n",
			wantErrIs:  cmdutil.CancelError,
		},
		{
			name:       "declining the prompt deletes nothing",
			artifacts:  numbers(7),
			tty:        true,
			wantCalls:  []string{"Get 7"},
			wantPrompt: "Delete artifact 7 (report) from monalisa/monas-cafe#123?",
			wantStdout: "! Deleted artifacts cannot be recovered.\n",
			wantErrIs:  cmdutil.CancelError,
		},
		{
			name:       "a prompt error deletes nothing",
			artifacts:  numbers(7),
			tty:        true,
			promptErr:  errors.New("could not prompt: EOF"),
			wantCalls:  []string{"Get 7"},
			wantPrompt: "Delete artifact 7 (report) from monalisa/monas-cafe#123?",
			wantStdout: "! Deleted artifacts cannot be recovered.\n",
			wantErr:    "could not prompt: EOF",
		},
		{
			name:       "without --yes, a failed lookup deletes nothing and doesn't prompt",
			artifacts:  numbers(7, 9),
			tty:        true,
			wantCalls:  []string{"Get 7", "Get 9"},
			wantStderr: "X Failed to delete artifact 9: Not Found\nNo artifacts were deleted.\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "with --yes, a failed lookup fails only its artifact",
			artifacts:  numbers(9, 7),
			confirmed:  true,
			wantCalls:  []string{"Get 9", "Get 7", "Delete 7"},
			wantStderr: "9: Not Found\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "piped, a failed deletion is a line with the server's message",
			artifacts:  []shared.Identifier{{Name: "notes"}, {Number: 7}},
			confirmed:  true,
			deleteErrs: map[string]error{"notes": apiError(404, "Not Found")},
			wantCalls:  []string{"Get 7", "Delete notes", "Delete 7"},
			wantStderr: "notes: Not Found\n",
			wantErrIs:  cmdutil.SilentError,
		},
		{
			name:       "in a terminal, a failed deletion is its failure line",
			artifacts:  []shared.Identifier{{Name: "notes"}, {Number: 7}},
			confirmed:  true,
			tty:        true,
			deleteErrs: map[string]error{"notes": apiError(403, "Must have admin rights to Repository.")},
			wantCalls:  []string{"Get 7", "Delete notes", "Delete 7"},
			wantStderr: "X Failed to delete artifact \"notes\": Must have admin rights to Repository.\n✓ Deleted artifact 7 (report) from monalisa/monas-cafe#123\n",
			wantErrIs:  cmdutil.SilentError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ios, _, stdout, stderr := iostreams.Test()
			ios.SetStdinTTY(tt.tty)
			ios.SetStdoutTTY(tt.tty)
			ios.SetStderrTTY(tt.tty)
			repo := ghrepo.New("monalisa", "monas-cafe")

			var calls []string
			mock := &client.ArtifactClientMock{
				GetFunc: func(_ ghrepo.Interface, _ int, number int) (*client.ArtifactWithVersions, error) {
					calls = append(calls, fmt.Sprintf("Get %d", number))
					name, ok := artifacts[number]
					if !ok {
						return nil, apiError(404, "Not Found")
					}
					return &client.ArtifactWithVersions{Artifact: client.Artifact{Number: number, Type: client.TypeGeneric, Name: name}}, nil
				},
				DeleteFunc: func(_ ghrepo.Interface, _ int, identifier string) error {
					calls = append(calls, "Delete "+identifier)
					return tt.deleteErrs[identifier]
				},
			}
			pm := &prompterStub{confirm: tt.confirm, err: tt.promptErr}

			opts := &DeleteOptions{
				IO:         ios,
				BaseRepo:   func() (ghrepo.Interface, error) { return repo, nil },
				Client:     func() (client.ArtifactClient, error) { return mock, nil },
				Prompter:   pm,
				PullNumber: 123,
				Artifacts:  tt.artifacts,
				Confirmed:  tt.confirmed,
			}

			err := deleteRun(opts)

			assert.Equal(t, tt.wantCalls, calls)
			switch {
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
			case tt.wantErr != "":
				require.EqualError(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
			}
			if tt.wantPrompt == "" {
				assert.Empty(t, pm.prompts)
			} else {
				assert.Equal(t, []string{tt.wantPrompt}, pm.prompts)
			}
			assert.Equal(t, tt.wantStdout, stdout.String())
			assert.Equal(t, tt.wantStderr, stderr.String())
		})
	}
}
