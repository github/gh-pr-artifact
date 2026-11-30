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
	artifacts   []api.Artifact
	listErr     error
	listRepo    repository.Repository
	listNumber  int
	listOptions api.ListOptions
	gets        []int
	putErr      error
	putUpdated  bool
	written     []api.Artifact
	deleted     []int
	deleteErrs  map[int]error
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

func (f *fakeClient) GetArtifact(_ context.Context, repo repository.Repository, _ int, number int) (api.Artifact, error) {
	f.listRepo = repo
	f.gets = append(f.gets, number)
	return findArtifact(f.artifacts, number)
}

func (f *fakeClient) DeleteArtifact(_ context.Context, _ repository.Repository, _ int, number int) error {
	if err := f.deleteErrs[number]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, number)
	return nil
}

func (f *fakeClient) UploadAttachment(_ context.Context, _ repository.Repository, _ api.PullRequest, asset attachments.UserAsset) (string, error) {
	f.uploads++
	return f.upload(asset)
}

func (f *fakeClient) CreateArtifact(_ context.Context, _ repository.Repository, _ int, name, body, commit, artifactType string) (api.Artifact, error) {
	return f.save(api.Artifact{Number: f.puts + 7, Name: name, Type: artifactType, Created: !f.putUpdated}, body, commit)
}

func (f *fakeClient) UpdateArtifact(_ context.Context, _ repository.Repository, _ int, number int, body, commit string) (api.Artifact, error) {
	artifact, err := findArtifact(f.artifacts, number)
	if err != nil {
		return api.Artifact{}, err
	}
	return f.save(artifact, body, commit)
}

func (f *fakeClient) save(artifact api.Artifact, body, commit string) (api.Artifact, error) {
	f.puts++
	f.putBody = body
	f.putCommit = commit
	if f.putErr != nil {
		return api.Artifact{}, f.putErr
	}
	artifact.ID = 42
	artifact.Body = body
	artifact.CommitOID = commit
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
