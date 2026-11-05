package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/api"
)

func TestList(t *testing.T) {
	oid := strings.Repeat("a", 40)
	artifacts := []api.Artifact{
		{Number: 1, Name: "visual report", CommitOID: oid},
		{Number: 2, Name: "visual report", CommitOID: oid},
	}
	tests := []struct {
		name      string
		args      []string
		tty       bool
		artifacts []api.Artifact
		want      string
		repo      repository.Repository
	}{
		{
			name:      "repository flag",
			args:      []string{"list", "12", "-R", "octo/other"},
			artifacts: artifacts,
			want:      "1\tvisual report\t" + oid + "\n2\tvisual report\t" + oid + "\n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "other"},
		},
		{
			name:      "URL selects host and repository",
			args:      []string{"list", "https://git.example.com/team/project/pull/12", "-R", "ignored/repo"},
			artifacts: artifacts,
			want:      "1\tvisual report\t" + oid + "\n2\tvisual report\t" + oid + "\n",
			repo:      repository.Repository{Host: "git.example.com", Owner: "team", Name: "project"},
		},
		{
			name:      "terminal",
			args:      []string{"list", "12"},
			tty:       true,
			artifacts: artifacts,
			want:      "NUMBER  NAME           COMMIT\n1       visual report  aaaaaaa\n2       visual report  aaaaaaa\n",
			repo:      repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name: "empty piped",
			args: []string{"list", "12"},
			repo: repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
		{
			name: "empty terminal",
			args: []string{"list", "12"},
			tty:  true,
			want: "No artifacts found\n",
			repo: repository.Repository{Host: "github.com", Owner: "octo", Name: "project"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			fake := &fakeClient{artifacts: tt.artifacts}
			deps := testDependencies(&out, fake)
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
			if fake.listRepo != tt.repo || fake.listNumber != 12 || host != tt.repo.Host {
				t.Fatalf("unexpected target: %s %#v #%d", host, fake.listRepo, fake.listNumber)
			}
			if fake.puts != 0 || fake.uploads != 0 {
				t.Fatal("listing modified the pull request")
			}
		})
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
