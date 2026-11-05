package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	ghapi "github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/spf13/cobra"
)

func TestUploadAttachmentUsesScopedGrantAndVerifiesAsset(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "file bytes"); err != nil {
		t.Fatal(err)
	}
	asset := testAsset(t, "shot.png")
	expires := time.Date(2026, 11, 5, 18, 0, 0, 0, time.UTC)
	requests := 0

	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		switch request.URL.Host {
		case "api.github.localhost":
			if request.Method != http.MethodPost || request.URL.Path != "/repos/octo/project/pulls/12/artifacts/attachment-uploads" {
				t.Fatalf("unexpected reservation request: %s %s", request.Method, request.URL.String())
			}
			body, _ := io.ReadAll(request.Body)
			if string(body) != `{"name":"shot.png","content_type":"image/png","size":10}` {
				t.Fatalf("unexpected reservation body: %s", body)
			}
			return jsonResponse(http.StatusCreated, `{"upload_token":"secret-grant","asset_guid":"asset-1","expires_at":"2026-11-05T18:00:00Z"}`), nil
		case "uploads.github.localhost":
			if request.Method != http.MethodPost || request.URL.Path != "/user-attachments/assets" {
				t.Fatalf("unexpected upload request: %s %s", request.Method, request.URL.String())
			}
			query := request.URL.Query()
			if query.Get("pr_artifact_upload_token") != "secret-grant" || query.Get("repository_id") != "99" || query.Get("content_type") != "image/png" {
				t.Fatalf("unexpected upload query: %v", query)
			}
			if request.Header.Get("Authorization") != "token test-token" {
				t.Fatalf("missing authentication header: %q", request.Header.Get("Authorization"))
			}
			body, _ := io.ReadAll(request.Body)
			if string(body) != "file bytes" {
				t.Fatalf("unexpected upload body: %q", body)
			}
			return jsonResponse(http.StatusCreated, `{"url":"http://github.localhost/user-attachments/assets/asset-1"}`), nil
		default:
			t.Fatalf("unexpected host: %s", request.URL.Host)
			return nil, nil
		}
	})
	client.now = func() time.Time { return expires.Add(-time.Minute) }

	got, err := client.UploadAttachment(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12, RepositoryID: 99, HeadOID: strings.Repeat("a", 40)},
		asset,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://github.localhost/user-attachments/assets/asset-1" {
		t.Fatalf("unexpected URL: %s", got)
	}
	if requests != 2 {
		t.Fatalf("got %d requests, want 2", requests)
	}
}

func TestUploadAttachmentDoesNotLeakGrantInTransportError(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "bytes"); err != nil {
		t.Fatal(err)
	}
	asset := testAsset(t, "shot.png")

	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "api.github.localhost" {
			return jsonResponse(http.StatusCreated, `{"upload_token":"never-print-this","asset_guid":"asset-1","expires_at":"2026-11-05T18:00:00Z"}`), nil
		}
		return nil, errors.New("connection failed")
	})
	client.now = func() time.Time { return time.Date(2026, 11, 5, 17, 0, 0, 0, time.UTC) }

	_, err := client.UploadAttachment(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12, RepositoryID: 99},
		asset,
	)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "never-print-this") || strings.Contains(err.Error(), "pr_artifact_upload_token") {
		t.Fatalf("grant leaked in error: %v", err)
	}
}

func TestPutArtifactRequiresExactResponse(t *testing.T) {
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.EscapedPath() != "/repos/octo/project/pulls/12/artifacts/visual%20report" {
			t.Fatalf("unexpected path: %s", request.URL.EscapedPath())
		}
		return jsonResponse(http.StatusOK, `{"id":42,"number":7,"name":"visual report","body":"body","commit_oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), nil
	})

	artifact, err := client.PutArtifact(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12},
		"visual report",
		"body",
		strings.Repeat("a", 40),
	)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Number != 7 {
		t.Fatalf("unexpected artifact: %#v", artifact)
	}
}

func TestPutArtifactRejectsUnexpectedSuccessStatus(t *testing.T) {
	client := newTestClient(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusAccepted, `{}`), nil
	})
	_, err := client.PutArtifact(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12},
		"report",
		"body",
		strings.Repeat("a", 40),
	)
	if err == nil || err.Error() != "artifact upsert returned unexpected HTTP status 202" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateAssetURLRejectsUnexpectedIdentityOrHost(t *testing.T) {
	tests := []struct {
		name string
		url  string
		guid string
	}{
		{name: "wrong host", url: "https://example.com/user-attachments/assets/asset-1", guid: "asset-1"},
		{name: "wrong identity", url: "https://github.com/user-attachments/assets/asset-2", guid: "asset-1"},
		{name: "query", url: "https://github.com/user-attachments/assets/asset-1?download=1", guid: "asset-1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateAssetURL(test.url, "github.com", test.guid); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestResolvePullRequestValidatesTarget(t *testing.T) {
	client := newTestClient(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"number":12,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"repo":{"id":99,"full_name":"octo/project"}}}`), nil
	})
	got, err := client.ResolvePullRequest(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		12,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got.RepositoryID != 99 || got.HeadOID != strings.Repeat("a", 40) {
		t.Fatalf("unexpected pull request: %#v", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func newTestClient(t *testing.T, transport roundTripFunc) *client {
	t.Helper()
	options := ghapi.ClientOptions{
		Host:         "github.localhost",
		AuthToken:    "test-token",
		Transport:    transport,
		LogIgnoreEnv: true,
	}
	rest, err := ghapi.NewRESTClient(options)
	if err != nil {
		t.Fatal(err)
	}
	httpClient, err := ghapi.NewHTTPClient(options)
	if err != nil {
		t.Fatal(err)
	}
	return &client{rest: rest, httpClient: httpClient, now: time.Now}
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testAsset(t *testing.T, path string) attachments.UserAsset {
	t.Helper()
	command := &cobra.Command{}
	flag := attachments.AddFlag(command)
	if err := command.Flags().Set("attach", path); err != nil {
		t.Fatal(err)
	}
	assets, err := flag.UserAssets()
	if err != nil {
		t.Fatal(err)
	}
	return assets[0]
}

func osWriteFile(path, contents string) error {
	return os.WriteFile(path, []byte(contents), 0o600)
}
