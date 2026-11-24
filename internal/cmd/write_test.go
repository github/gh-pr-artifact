package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
)

func TestCreateTextOnlyDefaultsToPullHead(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeClient{
		resolved: api.PullRequest{Number: 12, RepositoryID: 99, HeadOID: strings.Repeat("a", 40)},
		artifact: api.Artifact{ID: 42, Number: 7, Name: "report", Body: "hello", CommitOID: strings.Repeat("a", 40)},
	}

	command := NewCreateCmd(testDependencies(&out, fake))
	command.SetArgs([]string{"12", "--repo", "github.com/octo/project", "--name", "report", "--body", "hello"})

	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if fake.putCommit != strings.Repeat("a", 40) || fake.putBody != "hello" {
		t.Fatalf("unexpected put: commit=%q body=%q", fake.putCommit, fake.putBody)
	}
	if fake.uploads != 0 {
		t.Fatalf("unexpected uploads: %d", fake.uploads)
	}
	if got, want := out.String(), "created\t7\treport\t\t\n"; got != want {
		t.Fatalf("output %q, want %q", got, want)
	}
}

func TestCreateEmbeddedHTMLType(t *testing.T) {
	var out bytes.Buffer
	fake := &fakeClient{}
	command := NewCreateCmd(testDependencies(&out, fake))
	command.SetArgs([]string{"12", "--repo", "github.com/octo/project", "--name", "html-report", "--body", "<h1>Results</h1>", "--type", "embedded_html"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(fake.written) != 1 || fake.written[0].Type != api.ArtifactTypeEmbeddedHTML {
		t.Fatalf("unexpected artifact: %#v", fake.written)
	}
}

func TestCreatePublishesSuccessfulUploadsAfterLaterFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"before.png", "after.png"} {
		if err := os.WriteFile(path, []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out bytes.Buffer
	fake := &fakeClient{
		resolved: api.PullRequest{Number: 12, RepositoryID: 99, HeadOID: strings.Repeat("a", 40)},
		artifact: api.Artifact{ID: 42, Number: 7, Name: "report", CommitOID: strings.Repeat("a", 40)},
		upload: func(asset attachments.UserAsset) (string, error) {
			if asset.Name() == "after.png" {
				return "", errors.New("upload denied")
			}
			return "https://github.com/user-attachments/assets/before", nil
		},
	}
	command := NewCreateCmd(testDependencies(&out, fake))
	command.SetArgs([]string{
		"12", "--repo", "github.com/octo/project",
		"--name", "report", "--body", "Results",
		"--attach", "before.png", "--attach", "after.png",
	})

	err := command.Execute()
	if !errors.Is(err, ErrSilent) {
		t.Fatalf("unexpected error: %v", err)
	}
	wantBody := "Results\n\n![before](https://github.com/user-attachments/assets/before)"
	if fake.putBody != wantBody {
		t.Fatalf("put body:\n%s\nwant:\n%s", fake.putBody, wantBody)
	}
	fake.artifact.Body = wantBody
	if fake.uploads != 2 || fake.puts != 1 {
		t.Fatalf("uploads=%d puts=%d", fake.uploads, fake.puts)
	}
	if got := out.String(); !strings.HasPrefix(got, "created\t7\treport\t\tupload denied") {
		t.Fatalf("unexpected output: %q", got)
	}
}

func TestCreateDoesNotPublishWhenFirstUploadFails(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	fake := &fakeClient{
		resolved: api.PullRequest{Number: 12, RepositoryID: 99, HeadOID: strings.Repeat("a", 40)},
		upload: func(attachments.UserAsset) (string, error) {
			return "", errors.New("upload disabled")
		},
	}
	command := NewCreateCmd(testDependencies(&out, fake))
	command.SetArgs([]string{
		"12", "--repo", "github.com/octo/project",
		"--name", "report", "--body", "Results", "--attach", "shot.png",
	})

	err := command.Execute()
	if !errors.Is(err, ErrSilent) {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.puts != 0 {
		t.Fatalf("artifact was published %d times", fake.puts)
	}
	if got := out.String(); !strings.HasPrefix(got, "failed\t\treport\t\tupload disabled") {
		t.Fatalf("unexpected output: %q", got)
	}
}

func TestCreateValidatesBeforeCreatingClient(t *testing.T) {
	clientCreated := false
	deps := testDependencies(io.Discard, &fakeClient{})
	deps.ClientFactory = func(string) (api.Client, error) {
		clientCreated = true
		return &fakeClient{}, nil
	}
	command := NewCreateCmd(deps)
	command.SetArgs([]string{"12", "--repo", "github.com/octo/project", "--name", "bad/name", "--body", "hello"})

	err := command.Execute()
	if err == nil || !strings.Contains(err.Error(), "`--name` must start and end") {
		t.Fatalf("unexpected error: %v", err)
	}
	if clientCreated {
		t.Fatal("client was created before local validation completed")
	}
}

type fakeClient struct {
	resolved    api.PullRequest
	artifact    api.Artifact
	artifacts   []api.Artifact
	listErr     error
	listRepo    repository.Repository
	listNumber  int
	listOptions api.ListOptions
	user        api.Actor
	userErr     error
	putErr      error
	putUpdated  bool
	written     []api.Artifact
	deleted     []string
	deleteErr   error
	upload      func(attachments.UserAsset) (string, error)

	uploads   int
	puts      int
	putBody   string
	putCommit string
}

func (f *fakeClient) ResolvePullRequest(context.Context, repository.Repository, int) (api.PullRequest, error) {
	return f.resolved, nil
}

func (f *fakeClient) ListArtifacts(_ context.Context, repo repository.Repository, number int, options api.ListOptions) ([]api.Artifact, error) {
	f.listRepo = repo
	f.listNumber = number
	f.listOptions = options
	return f.artifacts, f.listErr
}

func (f *fakeClient) CurrentUser(context.Context) (api.Actor, error) {
	if f.userErr != nil {
		return api.Actor{}, f.userErr
	}
	if f.user.ID == 0 {
		return api.Actor{ID: 1, Login: "octo"}, nil
	}
	return f.user, nil
}

func (f *fakeClient) DeleteArtifact(_ context.Context, _ repository.Repository, _ int, name string) error {
	f.deleted = append(f.deleted, name)
	return f.deleteErr
}

func (f *fakeClient) UploadAttachment(_ context.Context, _ repository.Repository, _ api.PullRequest, asset attachments.UserAsset) (string, error) {
	f.uploads++
	return f.upload(asset)
}

func (f *fakeClient) PutArtifact(_ context.Context, _ repository.Repository, _ api.PullRequest, name, body, commit, artifactType string) (api.Artifact, error) {
	f.puts++
	f.putBody = body
	f.putCommit = commit
	if f.putErr != nil {
		return api.Artifact{}, f.putErr
	}
	artifact := f.artifact
	artifact.Name = name
	artifact.Body = body
	artifact.CommitOID = commit
	artifact.Type = artifactType
	if artifact.ID == 0 {
		artifact.ID = 42
	}
	if artifact.Number == 0 {
		artifact.Number = f.puts + 6
	}
	artifact.Created = !f.putUpdated
	f.written = append(f.written, artifact)
	return artifact, nil
}

func testDependencies(out io.Writer, client api.Client) Dependencies {
	return Dependencies{
		In:          io.NopCloser(strings.NewReader("")),
		Out:         out,
		ErrOut:      out,
		IsStdoutTTY: func() bool { return false },
		CurrentRepo: func() (repository.Repository, error) {
			return repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, nil
		},
		ClientFactory: func(string) (api.Client, error) {
			return client, nil
		},
	}
}
