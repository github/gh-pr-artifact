package target

import (
	"errors"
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
