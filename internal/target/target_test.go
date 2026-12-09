package target

import (
	"errors"
	"slices"
	"testing"

	"github.com/cli/go-gh/v2/pkg/repository"
)

func TestResolveURLWinsOverRepoSelection(t *testing.T) {
	currentCalled := false
	got, err := Resolve(
		"https://acme.ghe.com/octo/project/pull/42",
		"github.com/ignored/repo",
		func() (repository.Repository, error) {
			currentCalled = true
			return repository.Repository{}, errors.New("should not be called")
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if currentCalled {
		t.Fatal("current repository lookup was called")
	}
	if got.Number != 42 || got.Repository.Host != "acme.ghe.com" || got.Repository.Owner != "octo" || got.Repository.Name != "project" {
		t.Fatalf("unexpected target: %#v", got)
	}
}

func TestResolveNumberUsesExplicitRepo(t *testing.T) {
	got, err := Resolve("7", "example.com/octo/project", func() (repository.Repository, error) {
		return repository.Repository{}, errors.New("should not be called")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 7 || got.Repository.Host != "example.com" || got.Repository.Owner != "octo" || got.Repository.Name != "project" {
		t.Fatalf("unexpected target: %#v", got)
	}
}

func TestResolveRejectsInvalidPullURL(t *testing.T) {
	_, err := Resolve("https://github.com/octo/project/issues/42", "", repository.Current)
	if err == nil || err.Error() != `invalid pull request URL: "https://github.com/octo/project/issues/42"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResolveArtifacts(t *testing.T) {
	current := func() (repository.Repository, error) {
		return repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, nil
	}
	for _, tt := range []struct {
		args []string
		want Pull
		ids  []Identifier
		err  string
	}{
		{args: []string{"12", "7", "test results"}, want: Pull{Repository: repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, Number: 12}, ids: []Identifier{{Number: 7}, {Name: "test results"}}},
		{args: []string{"https://acme.ghe.com/team/app/pull/3/artifacts/5", "https://acme.ghe.com/team/app/pull/3/artifacts/6/"}, want: Pull{Repository: repository.Repository{Host: "acme.ghe.com", Owner: "team", Name: "app"}, Number: 3}, ids: []Identifier{{Number: 5}, {Number: 6}}},
		{args: []string{"12"}, err: MissingArtifactMessage},
		{args: []string{"https://github.com/octo/project/pull/12"}, err: MissingArtifactMessage},
		{args: []string{"12", "7", "7"}, err: "duplicate artifact number: 7"},
		{args: []string{"12", "report", "report"}, err: `duplicate artifact name: "report"`},
		{args: []string{"12", "0"}, err: `invalid artifact number: "0"`},
		{args: []string{"https://github.com/octo/project/pull/12/files"}, err: `invalid artifact URL: "https://github.com/octo/project/pull/12/files"`},
		{args: []string{"https://github.com/octo/project/pull/12/artifacts/7", "https://github.com/octo/project/pull/13/artifacts/8"}, err: "artifact URLs must all be on the same pull request"},
	} {
		pull, ids, err := ResolveArtifacts(tt.args, "", current)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Fatalf("%v: error %v, want %q", tt.args, err, tt.err)
			}
			continue
		}
		if err != nil || pull != tt.want || !slices.Equal(ids, tt.ids) {
			t.Fatalf("%v: pull=%#v ids=%v error=%v", tt.args, pull, ids, err)
		}
	}
	if _, _, err := ResolveArtifact([]string{"https://github.com/octo/project/pull/12/artifacts/7", "8"}, "", current); err == nil || err.Error() != "too many arguments" {
		t.Fatalf("unexpected error: %v", err)
	}
}
