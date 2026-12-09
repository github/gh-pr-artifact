package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/api"
)

func TestList(t *testing.T) {
	oid := strings.Repeat("a", 40)
	updated := time.Now().UTC().Truncate(time.Second).Add(-150 * time.Minute)
	artifacts := []api.Artifact{
		{Number: 1, Name: "visual report", Type: api.ArtifactTypeGeneric, CommitOID: oid, UpdatedAt: &updated},
		{Number: 2, Name: "visual report", Type: api.ArtifactTypeEmbeddedHTML, CommitOID: oid},
	}
	tests := []struct {
		name       string
		args       []string
		tty        bool
		artifacts  []api.Artifact
		want       string
		wantErrOut string
		repo       repository.Repository
	}{
		{
			name:      "repository flag",
			args:      []string{"list", "12", "-R", "octo/other"},
			artifacts: artifacts,
			want:      "1\tvisual report\tgeneric\t" + oid + "\t" + updated.Format(time.RFC3339) + "\n2\tvisual report\tembedded_html\t" + oid + "\t\n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "other"},
		},
		{
			name:      "URL selects host and repository",
			args:      []string{"list", "https://git.example.com/team/project/pull/12", "-R", "ignored/repo"},
			artifacts: artifacts,
			want:      "1\tvisual report\tgeneric\t" + oid + "\t" + updated.Format(time.RFC3339) + "\n2\tvisual report\tembedded_html\t" + oid + "\t\n",
			repo:      repository.Repository{Host: "git.example.com", Owner: "team", Name: "project"},
		},
		{
			name:      "terminal",
			args:      []string{"list", "12"},
			tty:       true,
			artifacts: artifacts,
			want:      "\nShowing 2 artifacts on octo/project#12\n\nNUMBER  NAME           TYPE           COMMIT   UPDATED\n1       visual report  generic        aaaaaaa  about 2 hours ago\n2       visual report  embedded_html  aaaaaaa  \n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name:      "single unassociated artifact",
			args:      []string{"list", "12"},
			tty:       true,
			artifacts: []api.Artifact{{Number: 1, Name: "report", Type: api.ArtifactTypeGeneric}},
			want:      "\nShowing 1 artifact on octo/project#12\n\nNUMBER  NAME    TYPE     COMMIT  UPDATED\n1       report  generic          \n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name:      "unassociated artifact piped",
			args:      []string{"list", "12"},
			artifacts: []api.Artifact{{Number: 1, Name: "report", Type: api.ArtifactTypeGeneric}},
			want:      "1\treport\tgeneric\t\t\n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name:      "type filter",
			args:      []string{"list", "12", "--type", "embedded_html", "--limit", "1"},
			artifacts: append(artifacts, api.Artifact{Number: 3, Name: "coverage", Type: api.ArtifactTypeEmbeddedHTML}),
			want:      "2\tvisual report\tembedded_html\t" + oid + "\t\n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name:       "type filter empty terminal",
			args:       []string{"list", "12", "--type", "embedded_html"},
			tty:        true,
			artifacts:  []api.Artifact{{Number: 1, Name: "report", Type: api.ArtifactTypeGeneric}},
			wantErrOut: "no artifacts match your search on octo/project#12\n",
			repo:       repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name: "empty piped",
			args: []string{"list", "12"},
			repo: repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name:       "empty terminal",
			args:       []string{"list", "12"},
			tty:        true,
			wantErrOut: "no artifacts found on octo/project#12\n",
			repo:       repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			fake := &fakeClient{artifacts: tt.artifacts}
			deps := testDependencies(&out, fake)
			deps.ErrOut = &errOut
			deps.TerminalWidth = func() (int, error) { return 120, nil }
			deps.IsStdoutTTY = func() bool { return tt.tty }
			var host string
			deps.ClientFactory = func(h string) (api.Client, error) {
				host = h
				return fake, nil
			}
			command := NewRootCmd(deps, "test")
			command.SetArgs(tt.args)
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tt.want {
				t.Fatalf("output %q, want %q", got, tt.want)
			}
			if got := errOut.String(); got != tt.wantErrOut {
				t.Fatalf("stderr %q, want %q", got, tt.wantErrOut)
			}
			if fake.listRepo != tt.repo || fake.listNumber != 12 || host != tt.repo.Host {
				t.Fatalf("unexpected target: %s %#v #%d", host, fake.listRepo, fake.listNumber)
			}
			if fake.puts != 0 || fake.uploads != 0 {
				t.Fatal("listing modified the pull request")
			}
		})
	}
}

func TestListTruncatesTerminalButNotPipedOutput(t *testing.T) {
	name := strings.Repeat("report", 20)
	oid := strings.Repeat("a", 40)
	for _, tt := range []struct {
		tty   bool
		width int
	}{
		{tty: true, width: 40},
		{tty: true, width: 0},
		{tty: false, width: 40},
	} {
		var out bytes.Buffer
		deps := testDependencies(&out, &fakeClient{artifacts: []api.Artifact{{Number: 1, Name: name, CommitOID: oid}}})
		deps.IsStdoutTTY = func() bool { return tt.tty }
		deps.TerminalWidth = func() (int, error) { return tt.width, nil }
		command := NewRootCmd(deps, "test")
		command.SetArgs([]string{"list", "12"})
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if tt.tty {
			width := tt.width
			if width == 0 {
				width = 80
			}
			if !strings.Contains(out.String(), "NUMBER") {
				t.Fatalf("missing terminal table: %q", out.String())
			}
			for _, line := range strings.Split(out.String(), "\n") {
				if len(line) > width {
					t.Fatalf("terminal line exceeds width: %q", line)
				}
			}
			if strings.Contains(out.String(), name) {
				t.Fatal("terminal name was not truncated")
			}
		} else if want := "1\t" + name + "\t\t" + oid + "\t\n"; out.String() != want {
			t.Fatalf("output %q, want %q", out.String(), want)
		}
	}
}

func TestListReportsTerminalWidthFailure(t *testing.T) {
	var out bytes.Buffer
	cause := errors.New("terminal unavailable")
	deps := testDependencies(&out, &fakeClient{artifacts: []api.Artifact{{Number: 1, Name: "report"}}})
	deps.IsStdoutTTY = func() bool { return true }
	deps.TerminalWidth = func() (int, error) { return 0, cause }
	command := NewRootCmd(deps, "test")
	command.SetArgs([]string{"list", "12"})
	if err := command.Execute(); !errors.Is(err, cause) {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output on failure: %q", out.String())
	}
}

func TestListFailures(t *testing.T) {
	for _, stage := range []string{"client", "list"} {
		t.Run(stage, func(t *testing.T) {
			var out bytes.Buffer
			cause := errors.New("permission denied")
			deps := testDependencies(&out, &fakeClient{listErr: cause})
			if stage == "client" {
				deps.ClientFactory = func(string) (api.Client, error) {
					return nil, cause
				}
			}
			command := NewRootCmd(deps, "test")
			command.SetArgs([]string{"list", "12"})
			err := command.Execute()
			if !errors.Is(err, cause) || !strings.Contains(err.Error(), "failed to list artifacts") {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.Len() != 0 {
				t.Fatalf("unexpected output on failure: %q", out.String())
			}
		})
	}
}

func TestListValidatesTargetBeforeCreatingClient(t *testing.T) {
	for _, args := range [][]string{{"list"}, {"list", "12", "13"}, {"list", "invalid"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			deps := testDependencies(&bytes.Buffer{}, &fakeClient{})
			deps.ClientFactory = func(string) (api.Client, error) {
				t.Fatal("client created for invalid arguments")
				return nil, nil
			}
			command := NewRootCmd(deps, "test")
			command.SetArgs(args)
			if err := command.Execute(); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
