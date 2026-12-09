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
	"os"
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

// Artifact is a pull request artifact returned by the API. The API can return
// null for the users, commit, and timestamps.
type Artifact struct {
	ID             int64      `json:"id"`
	Number         int        `json:"number"`
	Type           string     `json:"type"`
	Name           string     `json:"name"`
	Body           string     `json:"body"`
	CommitOID      string     `json:"commit_oid"`
	Creator        *Actor     `json:"creator"`
	UpdatedByActor *Actor     `json:"updated_by_actor"`
	CreatedAt      *time.Time `json:"created_at"`
	UpdatedAt      *time.Time `json:"updated_at"`
	// URL is the artifact's page on GitHub. The API doesn't return it, so the
	// client builds it from the pull request and artifact number.
	URL     string `json:"-"`
	Created bool   `json:"-"`
}

// Version is one retained version of an artifact.
type Version struct {
	Version   int        `json:"version"`
	Name      string     `json:"name"`
	Body      string     `json:"body"`
	CommitOID string     `json:"commit_oid"`
	Actor     *Actor     `json:"actor"`
	CreatedAt *time.Time `json:"created_at"`
}

// ArtifactWithVersions is one artifact with its retained versions, newest
// first, as the API returns a single artifact.
type ArtifactWithVersions struct {
	Artifact
	Versions []Version
}

// Actor identifies a user or integration that wrote an artifact.
type Actor struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

const (
	ArtifactTypeGeneric      = "generic"
	ArtifactTypeEmbeddedHTML = "embedded_html"
)

// ArtifactTypes lists the artifact types the API accepts.
var ArtifactTypes = []string{ArtifactTypeGeneric, ArtifactTypeEmbeddedHTML}

// ListOptions selects retained versions and bounds pagination.
type ListOptions struct {
	CommitOID string
	Limit     int
}

// ArtifactUpdate is a partial update. A nil field keeps the current value.
type ArtifactUpdate struct {
	Body      *string `json:"body,omitempty"`
	CommitOID *string `json:"commit_oid,omitempty"`
}

// Client is the remote behavior used by the command. An identifier is an
// artifact number, which selects any artifact, or a name, which selects the
// authenticated user's own artifact.
type Client interface {
	ResolvePullRequest(context.Context, repository.Repository, int) (PullRequest, error)
	UploadAttachment(context.Context, repository.Repository, PullRequest, attachments.UserAsset) (string, error)
	PutArtifact(context.Context, repository.Repository, PullRequest, string, string, string, string) (Artifact, error)
	GetArtifact(context.Context, repository.Repository, int, int) (ArtifactWithVersions, error)
	UpdateArtifact(context.Context, repository.Repository, int, string, ArtifactUpdate) (Artifact, error)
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
	var uploadToken string
	if os.Getenv("GITHUB_ACTIONS") == "true" && strings.EqualFold(repo.Host, "github.com") {
		var err error
		uploadToken, err = c.reserveAttachmentUpload(ctx, pull, asset)
		if err != nil {
			return "", fmt.Errorf("failed to reserve %s for upload: %w", asset.Path(), err)
		}
	}
	uploadURL := nativeUploadURL(repo.Host)
	query := uploadURL.Query()
	query.Set("name", asset.Name())
	query.Set("content_type", asset.ContentType())
	query.Set("repository_id", strconv.FormatInt(pull.RepositoryID, 10))
	if uploadToken != "" {
		query.Set("upload_token", uploadToken)
	}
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
		if response.StatusCode == http.StatusNotFound && uploadToken == "" {
			io.Copy(io.Discard, response.Body)
			return "", fmt.Errorf("could not upload %s: attaching files requires write access to the repository", asset.Path())
		}
		if uploadToken != "" {
			io.Copy(io.Discard, response.Body)
			return "", fmt.Errorf("failed to upload %s: attachment upload returned unexpected HTTP status %d", asset.Path(), response.StatusCode)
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

func (c *client) reserveAttachmentUpload(ctx context.Context, pull PullRequest, asset attachments.UserAsset) (string, error) {
	endpoint := fmt.Sprintf("repositories/%d/pulls/%d/artifacts/attachment-uploads", pull.RepositoryID, pull.Number)
	payload, err := json.Marshal(struct {
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
	}{Name: asset.Name(), Size: asset.Size(), ContentType: asset.ContentType()})
	if err != nil {
		return "", err
	}
	response, err := c.rest.RequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("attachment upload reservation returned unexpected HTTP status %d", response.StatusCode)
	}
	var grant struct {
		UploadToken string `json:"upload_token"`
		AssetGUID   string `json:"asset_guid"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.NewDecoder(response.Body).Decode(&grant); err != nil {
		return "", err
	}
	if grant.UploadToken == "" || grant.AssetGUID == "" || grant.ExpiresAt == "" {
		return "", errors.New("the server returned an incomplete attachment upload grant")
	}
	return grant.UploadToken, nil
}

func (c *client) PutArtifact(ctx context.Context, repo repository.Repository, pull PullRequest, name, body, commitOID, artifactType string) (Artifact, error) {
	payload, err := json.Marshal(struct {
		Body      string `json:"body"`
		CommitOID string `json:"commit_oid,omitempty"`
		Type      string `json:"type"`
	}{Body: body, CommitOID: commitOID, Type: artifactType})
	if err != nil {
		return Artifact{}, err
	}
	response, err := c.write(ctx, http.MethodPut, artifactEndpoint(repo, pull.Number, name), payload)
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
	normalize(&artifact, repo, pull.Number)
	if err := verifyArtifact(artifact, name, body, commitOID, artifactType); err != nil {
		return Artifact{}, err
	}
	artifact.Created = response.StatusCode == http.StatusCreated
	return artifact, nil
}

func (c *client) GetArtifact(ctx context.Context, repo repository.Repository, pullNumber, number int) (ArtifactWithVersions, error) {
	var result ArtifactWithVersions
	for page := 1; ; page++ {
		endpoint := fmt.Sprintf("%s?per_page=100&page=%d", artifactEndpoint(repo, pullNumber, strconv.Itoa(number)), page)
		var response struct {
			Artifact    Artifact  `json:"artifact"`
			Versions    []Version `json:"versions"`
			HasNextPage bool      `json:"has_next_page"`
		}
		if err := c.rest.DoWithContext(ctx, http.MethodGet, endpoint, nil, &response); err != nil {
			return ArtifactWithVersions{}, err
		}
		if page == 1 {
			result.Artifact = response.Artifact
			normalize(&result.Artifact, repo, pullNumber)
			if result.Number != number {
				return ArtifactWithVersions{}, fmt.Errorf("the server returned artifact %d instead of %d", result.Number, number)
			}
		}
		result.Versions = append(result.Versions, response.Versions...)
		if !response.HasNextPage || len(response.Versions) == 0 {
			return result, nil
		}
	}
}

func (c *client) UpdateArtifact(ctx context.Context, repo repository.Repository, pullNumber int, identifier string, update ArtifactUpdate) (Artifact, error) {
	if update.Body == nil && update.CommitOID == nil {
		return Artifact{}, errors.New("an artifact update requires a body or commit OID")
	}
	payload, err := json.Marshal(update)
	if err != nil {
		return Artifact{}, err
	}
	response, err := c.write(ctx, http.MethodPatch, artifactEndpoint(repo, pullNumber, identifier), payload)
	if err != nil {
		return Artifact{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		io.Copy(io.Discard, response.Body)
		return Artifact{}, fmt.Errorf("artifact update returned unexpected HTTP status %d", response.StatusCode)
	}
	var artifact Artifact
	if err := json.NewDecoder(response.Body).Decode(&artifact); err != nil {
		return Artifact{}, err
	}
	normalize(&artifact, repo, pullNumber)
	if artifact.ID < 1 || artifact.Number < 1 {
		return Artifact{}, errors.New("the server returned no artifact identity")
	}
	if number, err := strconv.Atoi(identifier); err == nil {
		if artifact.Number != number {
			return Artifact{}, fmt.Errorf("the server updated artifact %d instead of %d", artifact.Number, number)
		}
	} else if artifact.Name != identifier {
		return Artifact{}, fmt.Errorf("the server updated artifact %q instead of %q", artifact.Name, identifier)
	}
	if update.Body != nil && artifact.Body != *update.Body {
		return Artifact{}, errors.New("the server returned an artifact body that does not match the submitted body")
	}
	if update.CommitOID != nil && artifact.CommitOID != *update.CommitOID {
		return Artifact{}, fmt.Errorf("the server returned commit OID %q instead of %q", artifact.CommitOID, *update.CommitOID)
	}
	return artifact, nil
}

// write sends an artifact mutation, retrying a 503 up to twice.
func (c *client) write(ctx context.Context, method, endpoint string, payload []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		response, err := c.rest.RequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
		if err != nil {
			var httpErr *ghapi.HTTPError
			if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusServiceUnavailable && attempt < 2 {
				if err := waitForRetry(ctx, retryDelay(httpErr.Headers.Get("Retry-After"), attempt)); err != nil {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		return response, nil
	}
}

func retryDelay(value string, attempt int) time.Duration {
	const maxDelay = 5 * time.Second
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		if seconds >= int(maxDelay/time.Second) {
			return maxDelay
		}
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(max(time.Until(at), 0), maxDelay)
	}
	return 250 * time.Millisecond * time.Duration(1<<attempt)
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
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
		for i := range batch {
			normalize(&batch[i], repo, number)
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

func (c *client) DeleteArtifact(ctx context.Context, repo repository.Repository, pullNumber int, identifier string) error {
	response, err := c.rest.RequestWithContext(ctx, http.MethodDelete, artifactEndpoint(repo, pullNumber, identifier), nil)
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

// ArtifactURL returns the artifact's page on GitHub.
func ArtifactURL(repo repository.Repository, pullNumber, number int) string {
	scheme := "https"
	if strings.EqualFold(repo.Host, "github.localhost") {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s/%s/%s/pull/%d/artifacts/%d", scheme, repo.Host, escape(repo.Owner), escape(repo.Name), pullNumber, number)
}

func artifactEndpoint(repo repository.Repository, pullNumber int, identifier string) string {
	return fmt.Sprintf("repos/%s/%s/pulls/%d/artifacts/%s", escape(repo.Owner), escape(repo.Name), pullNumber, escape(identifier))
}

func normalize(artifact *Artifact, repo repository.Repository, pullNumber int) {
	if artifact.Type == "" {
		artifact.Type = ArtifactTypeGeneric
	}
	if artifact.Number > 0 {
		artifact.URL = ArtifactURL(repo, pullNumber, artifact.Number)
	}
}

func verifyArtifact(artifact Artifact, name, body, commitOID, artifactType string) error {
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
	if artifact.Type != artifactType {
		return fmt.Errorf("the server returned artifact type %q instead of %q", artifact.Type, artifactType)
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
