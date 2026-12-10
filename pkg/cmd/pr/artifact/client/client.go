// Package client is the REST API client for pull request artifacts. Commands
// reach the API through the ArtifactClient interface, so their tests can use
// the generated mock instead of HTTP stubs.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cli/cli/v2/api"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/internal/safeurl"
)

//go:generate moq -rm -out client_mock.go . ArtifactClient

// ArtifactClient is how the artifact commands reach the API. Every request
// goes to the host of the repository it is given. An identifier is an
// artifact number, which selects any artifact, or a name, which selects the
// authenticated user's own artifact.
type ArtifactClient interface {
	// PullRequest returns what a write needs to know about a pull request:
	// its repository's REST ID, which uploads are made against, and its head
	// commit, which new versions are associated with by default.
	PullRequest(repo ghrepo.Interface, number int) (*PullRequest, error)
	// CurrentUser returns the authenticated user on repo's host.
	CurrentUser(repo ghrepo.Interface) (*Actor, error)
	// List returns the artifacts on a pull request in the order the API
	// returns them, which is number order. commitOID selects versions: a
	// full commit OID, "current", "all", or empty for the API's default. A
	// limit of 0 lists every artifact.
	List(repo ghrepo.Interface, pullNumber int, commitOID string, limit int) ([]Artifact, error)
	// Get returns one artifact on a pull request, with its edit history.
	Get(repo ghrepo.Interface, pullNumber int, number int) (*ArtifactWithVersions, error)
	// Delete deletes one artifact from a pull request. The API can't restore
	// a deleted artifact.
	Delete(repo ghrepo.Interface, pullNumber int, identifier string) error
	// Publish creates the authenticated user's artifact with name, or saves
	// a new version of it, and returns it and whether it was created. An
	// empty commitOID saves an unassociated version. The API can't change an
	// artifact's type.
	Publish(repo ghrepo.Interface, pullNumber int, artifactType, name, body, commitOID string) (*Artifact, bool, error)
	// Update saves a new version of one artifact on a pull request and
	// returns the artifact. A nil body or commitOID keeps the current one.
	Update(repo ghrepo.Interface, pullNumber int, identifier string, body, commitOID *string) (*Artifact, error)
}

// maxPageSize is the most items one request asks for.
const maxPageSize = 100

type artifactClient struct {
	apiClient *api.Client
}

// NewArtifactClient returns an ArtifactClient that sends its requests through
// httpClient.
func NewArtifactClient(httpClient *http.Client) ArtifactClient {
	return &artifactClient{apiClient: api.NewClientFromHTTP(httpClient)}
}

func (c *artifactClient) PullRequest(repo ghrepo.Interface, number int) (*PullRequest, error) {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(number))
	if err != nil {
		return nil, err
	}

	var response struct {
		Number int `json:"number"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Repo struct {
				ID int64 `json:"id"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := c.apiClient.REST(repo.RepoHost(), "GET", u.String(), nil, &response); err != nil {
		return nil, err
	}
	return &PullRequest{Number: response.Number, RepositoryID: response.Base.Repo.ID, HeadOID: response.Head.SHA}, nil
}

func (c *artifactClient) CurrentUser(repo ghrepo.Interface) (*Actor, error) {
	var actor Actor
	if err := c.apiClient.REST(repo.RepoHost(), "GET", "user", nil, &actor); err != nil {
		return nil, err
	}
	return &actor, nil
}

// List follows the API's next page links until there are none or the limit
// is reached.
func (c *artifactClient) List(repo ghrepo.Interface, pullNumber int, commitOID string, limit int) ([]Artifact, error) {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(pullNumber), "artifacts")
	if err != nil {
		return nil, err
	}

	perPage := maxPageSize
	if limit > 0 && limit < maxPageSize {
		perPage = limit
	}
	u.SetQuery("per_page", strconv.Itoa(perPage))
	if commitOID != "" {
		u.SetQuery("commit_oid", commitOID)
	}

	artifacts := []Artifact{}
	next := u.String()
	for next != "" {
		var page []Artifact
		next, err = c.apiClient.RESTWithNext(repo.RepoHost(), "GET", next, nil, &page)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, page...)
		if limit > 0 && len(artifacts) >= limit {
			break
		}
	}

	if limit > 0 && len(artifacts) > limit {
		artifacts = artifacts[:limit]
	}
	for i := range artifacts {
		artifacts[i].normalize(repo, pullNumber)
	}
	return artifacts, nil
}

// Get requests pages of the edit history until the API reports no more.
func (c *artifactClient) Get(repo ghrepo.Interface, pullNumber int, number int) (*ArtifactWithVersions, error) {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(pullNumber), "artifacts", strconv.Itoa(number))
	if err != nil {
		return nil, err
	}
	u.SetQuery("per_page", strconv.Itoa(maxPageSize))

	var result ArtifactWithVersions
	for page := 1; ; page++ {
		u.SetQuery("page", strconv.Itoa(page))
		var response struct {
			Artifact    Artifact  `json:"artifact"`
			Versions    []Version `json:"versions"`
			HasNextPage bool      `json:"has_next_page"`
		}
		if err := c.apiClient.REST(repo.RepoHost(), "GET", u.String(), nil, &response); err != nil {
			return nil, err
		}
		if page == 1 {
			result.Artifact = response.Artifact
		}
		result.Versions = append(result.Versions, response.Versions...)
		if !response.HasNextPage || len(response.Versions) == 0 {
			break
		}
	}
	result.Artifact.normalize(repo, pullNumber)
	return &result, nil
}

func (c *artifactClient) Delete(repo ghrepo.Interface, pullNumber int, identifier string) error {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(pullNumber), "artifacts", identifier)
	if err != nil {
		return err
	}
	return c.apiClient.REST(repo.RepoHost(), "DELETE", u.String(), nil, nil)
}

// Publish reads the response's status, which is 201 Created for a new
// artifact and 200 OK for a new version of an existing one.
func (c *artifactClient) Publish(repo ghrepo.Interface, pullNumber int, artifactType, name, body, commitOID string) (*Artifact, bool, error) {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(pullNumber), "artifacts", name)
	if err != nil {
		return nil, false, err
	}

	payload, err := json.Marshal(struct {
		Type      string `json:"type"`
		Body      string `json:"body"`
		CommitOID string `json:"commit_oid,omitempty"`
	}{
		Type:      artifactType,
		Body:      body,
		CommitOID: commitOID,
	})
	if err != nil {
		return nil, false, err
	}

	resp, err := c.apiClient.Request(repo.RepoHost(), "PUT", u.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	var artifact Artifact
	if err := json.NewDecoder(resp.Body).Decode(&artifact); err != nil {
		return nil, false, err
	}
	artifact.normalize(repo, pullNumber)
	return &artifact, resp.StatusCode == http.StatusCreated, nil
}

// Update sends only the fields it changes, since the API keeps any field a
// request leaves out.
func (c *artifactClient) Update(repo ghrepo.Interface, pullNumber int, identifier string, body, commitOID *string) (*Artifact, error) {
	u, err := safeurl.JoinPath("repos", repo.RepoOwner(), repo.RepoName(), "pulls", strconv.Itoa(pullNumber), "artifacts", identifier)
	if err != nil {
		return nil, err
	}

	// omitempty leaves out a nil field, and still sends an empty string.
	payload, err := json.Marshal(struct {
		Body      *string `json:"body,omitempty"`
		CommitOID *string `json:"commit_oid,omitempty"`
	}{
		Body:      body,
		CommitOID: commitOID,
	})
	if err != nil {
		return nil, err
	}

	var artifact Artifact
	if err := c.apiClient.REST(repo.RepoHost(), "PATCH", u.String(), bytes.NewReader(payload), &artifact); err != nil {
		return nil, err
	}
	artifact.normalize(repo, pullNumber)
	return &artifact, nil
}

// normalize fills in what the API leaves out: the generic type, which an
// artifact saved without one has, and the URL of the artifact's page.
func (a *Artifact) normalize(repo ghrepo.Interface, pullNumber int) {
	if a.Type == "" {
		a.Type = TypeGeneric
	}
	if a.URL == "" && a.Number > 0 {
		a.URL = URL(repo, pullNumber, a.Number)
	}
}

// URL returns the page of artifact number on a pull request. The API doesn't
// return it.
func URL(repo ghrepo.Interface, pullNumber, number int) string {
	scheme := "https"
	if strings.EqualFold(repo.RepoHost(), "github.localhost") {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s/%s/%s/pull/%d/artifacts/%d", scheme, repo.RepoHost(), repo.RepoOwner(), repo.RepoName(), pullNumber, number)
}
