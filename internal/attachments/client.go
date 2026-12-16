package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cli/cli/v2/api"
	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/safeurl"
)

// Uploader attaches files to one upload target.
type Uploader struct {
	client           *api.Client
	host             string
	targetRepository int64
	reservation      *Reservation
}

// Reservation is the pull request artifact upload grant. Before each upload,
// the uploader asks the endpoint for an upload token for the file, then sends
// the token with the upload. GitHub Actions and codespace GITHUB_TOKENs can
// only upload with one.
type Reservation struct {
	// PullRequest is the pull request the files are attached to, in the
	// repository the uploads are made against.
	PullRequest int
}

// NewUploader prepares uploads against targetRepository, the numeric REST id
// of the repository the assets are uploaded against. With reservation, each
// upload first reserves an upload token for the pull request. It refuses what
// gh can tell will not upload.
//
// Unlike gh's uploader, it takes no viewer permission: the endpoint reports a
// missing permission, and a GitHub Actions token has none to check.
func NewUploader(httpClient *http.Client, host string, targetRepository int64, reservation *Reservation) (*Uploader, error) {
	if err := checkHost(host); err != nil {
		return nil, err
	}

	if targetRepository <= 0 {
		return nil, errors.New("could not determine which repository to attach files to")
	}

	return &Uploader{client: api.NewClientFromHTTP(httpClient), host: host, targetRepository: targetRepository, reservation: reservation}, nil
}

// checkHost rejects a host that cannot serve the upload endpoint. IsEnterprise
// is false for ghe.com tenants, so data residency keeps working.
func checkHost(host string) error {
	if auth.IsEnterprise(host) {
		return errors.New("attaching files is not supported on GitHub Enterprise Server")
	}
	return nil
}

// upload sends the file's bytes and returns the asset URL to reference
// from the markdown.
func (u *Uploader) upload(ctx context.Context, a UserAsset) (string, error) {
	assetURL, err := u.postAsset(ctx, a.getAsset())
	if err != nil {
		return "", newUploadError(err, a)
	}
	return assetURL, nil
}

// openFile is indirected so tests can stub file opening.
var openFile = func(path string) (io.ReadCloser, error) {
	return os.Open(path)
}

// postAsset does the request and reads the asset URL back. It takes the file
// rather than the UserAsset, because nothing about sending the bytes depends on
// how they render. It is separate so every way it can fail picks up the same
// explanation on the way out.
func (u *Uploader) postAsset(ctx context.Context, a asset) (string, error) {
	var uploadToken string
	if u.reservation != nil {
		var err error
		uploadToken, err = u.reserve(ctx, a)
		if err != nil {
			return "", fmt.Errorf("could not reserve the upload: %w", err)
		}
	}

	url, err := safeurl.JoinPathWithHostPrefix(userAssetUploadPrefix(u.host), "user-attachments", "assets")
	if err != nil {
		return "", err
	}
	url.SetQuery("name", filepath.Base(a.path))
	url.SetQuery("content_type", a.contentType)
	url.SetQuery("repository_id", strconv.FormatInt(u.targetRepository, 10))
	if uploadToken != "" {
		url.SetQuery("upload_token", uploadToken)
	}

	open := func() (io.ReadCloser, error) { return openFile(a.path) }

	f, err := open()
	if err != nil {
		return "", err
	}
	defer f.Close()

	req, err := http.NewRequestWithContext(ctx, "POST", url.String(), f)
	if err != nil {
		return "", err
	}
	req.ContentLength = a.info.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Accept", "application/vnd.github+json")
	// Without GetBody a redirect re-reads an exhausted reader.
	req.GetBody = open

	// The request is hand-built and sent with DoRequest rather than Request so
	// it can set ContentLength and GetBody, which Request cannot express.
	resp, err := u.client.DoRequest(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var asset struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&asset); err != nil {
		return "", err
	}
	if asset.URL == "" {
		return "", errors.New("the server returned no asset URL")
	}

	return asset.URL, nil
}

// reserve asks the pull request artifact upload grant endpoint for a token
// that lets this one file upload.
func (u *Uploader) reserve(ctx context.Context, a asset) (string, error) {
	path, err := safeurl.JoinPath("repositories", strconv.FormatInt(u.targetRepository, 10), "pulls", strconv.Itoa(u.reservation.PullRequest), "artifacts", "attachment-uploads")
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(struct {
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
	}{Name: filepath.Base(a.path), Size: a.info.Size(), ContentType: a.contentType})
	if err != nil {
		return "", err
	}
	var grant struct {
		UploadToken string `json:"upload_token"`
	}
	if err := u.client.REST(u.host, "POST", path.String(), bytes.NewReader(payload), &grant); err != nil {
		return "", err
	}
	if grant.UploadToken == "" {
		return "", errors.New("the server returned no upload token")
	}
	return grant.UploadToken, nil
}

// userAssetUploadPrefix is ghinstance.UserAssetUploadPrefix.
func userAssetUploadPrefix(hostname string) string {
	if strings.EqualFold(hostname, "github.localhost") {
		return fmt.Sprintf("http://uploads.%s/", hostname)
	}
	return fmt.Sprintf("https://uploads.%s/", hostname)
}

// newUploadError captures the status code so the message can name what the
// endpoint refused.
func newUploadError(err error, a UserAsset) error {
	uploadErr := &uploadError{Path: a.Path(), err: err}
	if httpError, ok := errors.AsType[api.HTTPError](err); ok {
		uploadErr.StatusCode = httpError.StatusCode
		uploadErr.Message = httpError.Message
		uploadErr.RetryAfter = httpError.Headers.Get("Retry-After")
	}
	return uploadErr
}

// uploadError reports a failed upload. StatusCode is zero when the request
// never reached the server.
type uploadError struct {
	Path       string
	StatusCode int
	RetryAfter string
	// Message is what the endpoint said, which api.HandleHTTPError has already
	// joined from the top level message and the per field ones.
	Message string
	err     error
}

func (e *uploadError) Error() string {
	switch e.StatusCode {
	case http.StatusNotFound:
		// The endpoint answers 404 rather than 403 when the token cannot write,
		// so the status code alone points at the wrong problem.
		return fmt.Sprintf("could not upload %s: attaching files requires write access to the repository", e.Path)
	case http.StatusUnprocessableEntity:
		if e.Message == "" {
			return fmt.Sprintf("could not upload %s", e.Path)
		}
		return fmt.Sprintf("could not upload %s: %s", e.Path, strings.ReplaceAll(e.Message, "\n", "; "))
	case http.StatusTooManyRequests:
		if e.RetryAfter == "" {
			return fmt.Sprintf("could not upload %s: rate limited; wait and try again", e.Path)
		}
		retryAfter := e.RetryAfter
		if seconds, err := strconv.Atoi(e.RetryAfter); err == nil {
			retryAfter = fmt.Sprintf("%d seconds", seconds)
		}
		return fmt.Sprintf("could not upload %s: rate limited; retry after %s", e.Path, retryAfter)
	}
	return fmt.Sprintf("failed to upload %s: %v", e.Path, e.err)
}

func (e *uploadError) Unwrap() error {
	return e.err
}
