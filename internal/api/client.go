package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	ghapi "github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/attachments"
)

// PullRequest is the resolved server-side target for an artifact write.
type PullRequest struct {
	Number       int
	RepositoryID int64
	HeadOID      string
}

// Artifact is a pull request artifact returned by the API.
type Artifact struct {
	ID        int64      `json:"id"`
	Number    int        `json:"number"`
	Name      string     `json:"name"`
	Body      string     `json:"body"`
	CommitOID string     `json:"commit_oid"`
	UpdatedAt *time.Time `json:"updated_at"`
	CreatedAt *time.Time `json:"created_at"`
	Creator   *Actor     `json:"creator"`
	Created   bool       `json:"-"`
}

// Actor identifies an artifact creator or the authenticated user.
type Actor struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// ListOptions selects retained versions and bounds pagination.
type ListOptions struct {
	CommitOID string
	Limit     int
}

// Client is the remote behavior used by the command.
type Client interface {
	ResolvePullRequest(context.Context, repository.Repository, int) (PullRequest, error)
	UploadAttachment(context.Context, repository.Repository, PullRequest, attachments.UserAsset) (string, error)
	PutArtifact(context.Context, repository.Repository, PullRequest, string, string, string) (Artifact, error)
	ListArtifacts(context.Context, repository.Repository, int, ListOptions) ([]Artifact, error)
	CurrentUser(context.Context) (Actor, error)
	DeleteArtifact(context.Context, repository.Repository, int, string) error
}

// Factory creates a host-specific client after the target host is selected.
type Factory func(string) (Client, error)

type client struct {
	rest       *ghapi.RESTClient
	httpClient *http.Client
}

// NewClient creates a go-gh client with authentication scoped to host.
func NewClient(host string) (Client, error) {
	options := ghapi.ClientOptions{
		Host:         host,
		LogIgnoreEnv: true,
	}
	rest, err := ghapi.NewRESTClient(options)
	if err != nil {
		return nil, err
	}
	httpClient, err := ghapi.NewHTTPClient(options)
	if err != nil {
		return nil, err
	}
	return &client{rest: rest, httpClient: httpClient}, nil
}

func (c *client) ResolvePullRequest(ctx context.Context, repo repository.Repository, number int) (PullRequest, error) {
	endpoint := fmt.Sprintf("repos/%s/%s/pulls/%d", escape(repo.Owner), escape(repo.Name), number)
	var response struct {
		Number int `json:"number"`
		Head   struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Repo struct {
				ID       int64  `json:"id"`
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := c.rest.DoWithContext(ctx, http.MethodGet, endpoint, nil, &response); err != nil {
		return PullRequest{}, err
	}
	if response.Number != number {
		return PullRequest{}, fmt.Errorf("the server returned pull request %d instead of %d", response.Number, number)
	}
	if response.Base.Repo.ID <= 0 {
		return PullRequest{}, errors.New("the server returned no repository identity")
	}
	expectedRepo := repo.Owner + "/" + repo.Name
	if !strings.EqualFold(response.Base.Repo.FullName, expectedRepo) {
		return PullRequest{}, fmt.Errorf("the server returned repository %q instead of %q", response.Base.Repo.FullName, expectedRepo)
	}
	if !validOID(response.Head.SHA) {
		return PullRequest{}, errors.New("the server returned an invalid pull request head OID")
	}
	return PullRequest{Number: number, RepositoryID: response.Base.Repo.ID, HeadOID: response.Head.SHA}, nil
}

func (c *client) UploadAttachment(ctx context.Context, repo repository.Repository, pull PullRequest, asset attachments.UserAsset) (string, error) {
	uploadURL := nativeUploadURL(repo.Host)
	query := uploadURL.Query()
	query.Set("name", asset.Name())
	query.Set("content_type", asset.ContentType())
	query.Set("repository_id", strconv.FormatInt(pull.RepositoryID, 10))
	uploadURL.RawQuery = query.Encode()

	open := asset.Open
	body, err := open()
	if err != nil {
		return "", fmt.Errorf("could not open %s for upload: %w", asset.Path(), err)
	}
	defer body.Close()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL.String(), body)
	if err != nil {
		return "", err
	}
	request.ContentLength = asset.Size()
	request.GetBody = open
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Content-Type", "application/octet-stream")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), safeRequestError(err))
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode == http.StatusNotFound {
			io.Copy(io.Discard, response.Body)
			return "", fmt.Errorf("could not upload %s: attaching files requires write access to the repository", asset.Path())
		}
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), ghapi.HandleHTTPError(response))
	}

	var uploaded struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), err)
	}
	if err := validateAssetURL(uploaded.URL, repo.Host); err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), err)
	}
	return uploaded.URL, nil
}

func (c *client) PutArtifact(ctx context.Context, repo repository.Repository, pull PullRequest, name, body, commitOID string) (Artifact, error) {
	payload, err := json.Marshal(struct {
		Body      string `json:"body"`
		CommitOID string `json:"commit_oid,omitempty"`
	}{Body: body, CommitOID: commitOID})
	if err != nil {
		return Artifact{}, err
	}
	endpoint := fmt.Sprintf(
		"repos/%s/%s/pulls/%d/artifacts/%s",
		escape(repo.Owner), escape(repo.Name), pull.Number, escape(name),
	)
	response, err := c.rest.RequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(payload))
	if err != nil {
		return Artifact{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		io.Copy(io.Discard, response.Body)
		return Artifact{}, fmt.Errorf("artifact upsert returned unexpected HTTP status %d", response.StatusCode)
	}
	var artifact Artifact
	if err := json.NewDecoder(response.Body).Decode(&artifact); err != nil {
		return Artifact{}, err
	}
	if err := verifyArtifact(artifact, name, body, commitOID); err != nil {
		return Artifact{}, err
	}
	artifact.Created = response.StatusCode == http.StatusCreated
	return artifact, nil
}

func (c *client) ListArtifacts(ctx context.Context, repo repository.Repository, number int, options ListOptions) ([]Artifact, error) {
	artifacts := []Artifact{}
	perPage := 100
	if options.Limit > 0 && options.Limit < perPage {
		perPage = options.Limit
	}
	for page := 1; ; page++ {
		endpoint := fmt.Sprintf(
			"repos/%s/%s/pulls/%d/artifacts?per_page=%d&page=%d",
			escape(repo.Owner), escape(repo.Name), number, perPage, page,
		)
		if options.CommitOID != "" {
			endpoint += "&commit_oid=" + url.QueryEscape(options.CommitOID)
		}
		response, err := c.rest.RequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			return nil, fmt.Errorf("artifact listing returned unexpected HTTP status %d", response.StatusCode)
		}
		var batch []Artifact
		err = json.NewDecoder(response.Body).Decode(&batch)
		response.Body.Close()
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, batch...)
		if options.Limit > 0 && len(artifacts) >= options.Limit {
			return artifacts[:options.Limit], nil
		}
		if !strings.Contains(response.Header.Get("Link"), `rel="next"`) {
			return artifacts, nil
		}
	}
}

func (c *client) CurrentUser(ctx context.Context) (Actor, error) {
	var actor Actor
	if err := c.rest.DoWithContext(ctx, http.MethodGet, "user", nil, &actor); err != nil {
		return Actor{}, fmt.Errorf("could not identify the authenticated artifact owner: %w", err)
	}
	if actor.ID < 1 {
		return Actor{}, errors.New("the server returned no authenticated user identity")
	}
	return actor, nil
}

func (c *client) DeleteArtifact(ctx context.Context, repo repository.Repository, number int, name string) error {
	endpoint := fmt.Sprintf("repos/%s/%s/pulls/%d/artifacts/%s", escape(repo.Owner), escape(repo.Name), number, escape(name))
	response, err := c.rest.RequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	io.Copy(io.Discard, response.Body)
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("artifact deletion returned unexpected HTTP status %d", response.StatusCode)
	}
	return nil
}

func verifyArtifact(artifact Artifact, name, body, commitOID string) error {
	if artifact.ID < 1 || artifact.Number < 1 {
		return errors.New("the server returned no artifact identity")
	}
	if artifact.Name != name {
		return fmt.Errorf("the server returned artifact name %q instead of %q", artifact.Name, name)
	}
	if artifact.Body != body {
		return errors.New("the server returned an artifact body that does not match the submitted body")
	}
	if artifact.CommitOID != commitOID {
		return fmt.Errorf("the server returned commit OID %q instead of %q", artifact.CommitOID, commitOID)
	}
	return nil
}

func validateAssetURL(rawURL, host string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || u.Hostname() == "" {
		return errors.New("the server returned an invalid asset URL")
	}
	expectedScheme := "https"
	if strings.EqualFold(host, "github.localhost") {
		expectedScheme = "http"
	}
	if u.Scheme != expectedScheme || !strings.EqualFold(u.Hostname(), host) || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the server returned an asset URL on an unexpected host")
	}
	assetID := strings.TrimPrefix(u.Path, "/user-attachments/assets/")
	if assetID == u.Path || assetID == "" || strings.Contains(assetID, "/") {
		return errors.New("the server returned an invalid asset URL")
	}
	return nil
}

func nativeUploadURL(host string) *url.URL {
	scheme := "https"
	if strings.EqualFold(host, "github.localhost") {
		scheme = "http"
	}
	return &url.URL{
		Scheme: scheme,
		Host:   "uploads." + host,
		Path:   "/user-attachments/assets",
	}
}

func safeRequestError(err error) error {
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		return fmt.Errorf("%s request failed: %w", requestErr.Op, requestErr.Err)
	}
	return err
}

func validOID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func escape(value string) string {
	return url.PathEscape(value)
}
