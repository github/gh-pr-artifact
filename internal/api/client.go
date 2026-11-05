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
	"path"
	"strconv"
	"strings"
	"time"

	ghapi "github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/attachments"
)

// PullRequest is the resolved server-side target for an upsert.
type PullRequest struct {
	Number       int
	RepositoryID int64
	HeadOID      string
}

// Artifact is the artifact returned by the named upsert endpoint.
type Artifact struct {
	ID        int64  `json:"id"`
	Number    int    `json:"number"`
	Name      string `json:"name"`
	Body      string `json:"body"`
	CommitOID string `json:"commit_oid"`
}

// Client is the remote behavior used by the command.
type Client interface {
	ResolvePullRequest(context.Context, repository.Repository, int) (PullRequest, error)
	UploadAttachment(context.Context, repository.Repository, PullRequest, attachments.UserAsset) (string, error)
	PutArtifact(context.Context, repository.Repository, PullRequest, string, string, string) (Artifact, error)
}

// Factory creates a host-specific client after the target host is selected.
type Factory func(string) (Client, error)

type client struct {
	rest       *ghapi.RESTClient
	httpClient *http.Client
	now        func() time.Time
}

// NewClient creates a go-gh client with authentication scoped to host.
func NewClient(host string) (Client, error) {
	options := ghapi.ClientOptions{
		Host:         host,
		LogIgnoreEnv: true,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rest, err := ghapi.NewRESTClient(options)
	if err != nil {
		return nil, err
	}
	httpClient, err := ghapi.NewHTTPClient(options)
	if err != nil {
		return nil, err
	}
	return &client{rest: rest, httpClient: httpClient, now: time.Now}, nil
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
	reservation, err := c.reserveAttachment(ctx, repo, pull, asset)
	if err != nil {
		return "", fmt.Errorf("could not reserve upload for %s: %w", asset.Path(), err)
	}
	if !reservation.ExpiresAt.After(c.now()) {
		return "", fmt.Errorf("could not upload %s: the upload grant is expired", asset.Path())
	}

	uploadURL := nativeUploadURL(repo.Host)
	query := uploadURL.Query()
	query.Set("name", asset.Name())
	query.Set("content_type", asset.ContentType())
	query.Set("repository_id", strconv.FormatInt(pull.RepositoryID, 10))
	query.Set("pr_artifact_upload_token", reservation.UploadToken)
	uploadURL.RawQuery = query.Encode()

	body, err := asset.Open()
	if err != nil {
		return "", fmt.Errorf("could not open %s for upload: %w", asset.Path(), err)
	}
	defer body.Close()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL.String(), body)
	if err != nil {
		return "", err
	}
	request.ContentLength = asset.Size()
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Content-Type", "application/octet-stream")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), safeRequestError(err))
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), ghapi.HandleHTTPError(response))
	}

	var uploaded struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), err)
	}
	if err := validateAssetURL(uploaded.URL, repo.Host, reservation.AssetGUID); err != nil {
		return "", fmt.Errorf("failed to upload %s: %w", asset.Path(), err)
	}
	return uploaded.URL, nil
}

type reservation struct {
	UploadToken string    `json:"upload_token"`
	AssetGUID   string    `json:"asset_guid"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func (c *client) reserveAttachment(ctx context.Context, repo repository.Repository, pull PullRequest, asset attachments.UserAsset) (reservation, error) {
	payload, err := json.Marshal(struct {
		Name        string `json:"name"`
		ContentType string `json:"content_type"`
		Size        int64  `json:"size"`
	}{
		Name:        asset.Name(),
		ContentType: asset.ContentType(),
		Size:        asset.Size(),
	})
	if err != nil {
		return reservation{}, err
	}
	endpoint := fmt.Sprintf(
		"repos/%s/%s/pulls/%d/artifacts/attachment-uploads",
		escape(repo.Owner), escape(repo.Name), pull.Number,
	)
	var response reservation
	if err := c.rest.DoWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload), &response); err != nil {
		return reservation{}, err
	}
	if response.UploadToken == "" || response.AssetGUID == "" || response.ExpiresAt.IsZero() {
		return reservation{}, errors.New("the server returned an incomplete upload grant")
	}
	return response, nil
}

func (c *client) PutArtifact(ctx context.Context, repo repository.Repository, pull PullRequest, name, body, commitOID string) (Artifact, error) {
	payload, err := json.Marshal(struct {
		Body      string `json:"body"`
		CommitOID string `json:"commit_oid"`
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
	return artifact, nil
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

func validateAssetURL(rawURL, host, assetGUID string) error {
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
	if path.Dir(u.Path) != "/user-attachments/assets" || path.Base(u.Path) != assetGUID {
		return errors.New("the server returned an asset URL that does not match the reserved asset")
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
