package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	ghapi "github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/spf13/cobra"
)

func TestUploadAttachmentUsesRepositoryScopedUserAssetEndpoint(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "file bytes"); err != nil {
		t.Fatal(err)
	}
	asset := testAsset(t, "shot.png")
	requests := 0

	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Host != "uploads.github.localhost" || request.Method != http.MethodPost || request.URL.Path != "/user-attachments/assets" {
			t.Fatalf("unexpected upload request: %s %s", request.Method, request.URL.String())
		}
		query := request.URL.Query()
		if query.Get("name") != "shot.png" || query.Get("repository_id") != "99" || query.Get("content_type") != "image/png" {
			t.Fatalf("unexpected upload query: %v", query)
		}
		if request.Header.Get("Authorization") != "token test-token" {
			t.Fatalf("missing authentication header: %q", request.Header.Get("Authorization"))
		}
		if request.ContentLength != 10 {
			t.Fatalf("unexpected content length: %d", request.ContentLength)
		}
		if request.GetBody == nil {
			t.Fatal("upload request cannot be replayed after a redirect")
		}
		body, _ := io.ReadAll(request.Body)
		if string(body) != "file bytes" {
			t.Fatalf("unexpected upload body: %q", body)
		}
		return jsonResponse(http.StatusCreated, `{"url":"http://github.localhost/user-attachments/assets/asset-1"}`), nil
	})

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
	if requests != 1 {
		t.Fatalf("got %d requests, want 1", requests)
	}
}

func TestUploadAttachmentExplainsNotFoundAsMissingWriteAccess(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "bytes"); err != nil {
		t.Fatal(err)
	}
	asset := testAsset(t, "shot.png")
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "uploads.github.localhost" {
			t.Fatalf("unexpected host: %s", request.URL.Host)
		}
		return jsonResponse(http.StatusNotFound, `{"message":"Not Found"}`), nil
	})

	_, err := client.UploadAttachment(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12, RepositoryID: 99},
		asset,
	)
	if err == nil {
		t.Fatal("expected an error")
	}
	if got, want := err.Error(), "could not upload shot.png: attaching files requires write access to the repository"; got != want {
		t.Fatalf("error %q, want %q", got, want)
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

func TestListArtifactsPaginates(t *testing.T) {
	requests := 0
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		if request.Method != http.MethodGet || request.URL.Path != "/repos/octo/project/pulls/12/artifacts" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
		}
		if got, want := request.URL.RawQuery, fmt.Sprintf("per_page=100&page=%d", requests); got != want {
			t.Fatalf("query %q, want %q", got, want)
		}
		if request.Header.Get("Authorization") != "token test-token" {
			t.Fatal("missing authentication")
		}
		switch requests {
		case 1:
			response := jsonResponse(http.StatusOK, `[{"id":42,"number":1,"name":"report","body":"first","commit_oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]`)
			response.Header.Set("Link", `<http://api.github.localhost/repositories/99/pulls/12/artifacts?per_page=100&page=2>; rel="next"`)
			return response, nil
		case 2:
			response := jsonResponse(http.StatusOK, `[{"id":43,"number":2,"name":"report","body":"second","commit_oid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]`)
			response.Header.Set("Link", `<http://api.github.localhost/repositories/99/pulls/12/artifacts?per_page=100&page=1>; rel="prev"`)
			return response, nil
		default:
			t.Fatalf("unexpected page %d", requests)
			return nil, nil
		}
	})
	artifacts, err := client.ListArtifacts(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		12,
	)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(artifacts) != 2 || artifacts[0].Number != 1 || artifacts[1].Number != 2 || artifacts[1].Body != "second" {
		t.Fatalf("unexpected listing after %d requests: %#v", requests, artifacts)
	}
}

func TestListArtifactsEmptyAndErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "empty", status: http.StatusOK, body: `[]`},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"Not Found"}`, wantErr: "Not Found"},
		{name: "malformed", status: http.StatusOK, body: `{`, wantErr: "unexpected EOF"},
		{name: "unexpected status", status: http.StatusAccepted, body: `[]`, wantErr: "unexpected HTTP status 202"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestClient(t, func(*http.Request) (*http.Response, error) {
				return jsonResponse(tt.status, tt.body), nil
			})
			artifacts, err := client.ListArtifacts(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12)
			if tt.wantErr == "" {
				if err != nil || len(artifacts) != 0 {
					t.Fatalf("artifacts=%#v error=%v", artifacts, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestListArtifactsDiscardsPartialResultsOnFailure(t *testing.T) {
	requests := 0
	client := newTestClient(t, func(*http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			response := jsonResponse(http.StatusOK, `[{"id":42,"number":1,"name":"report"}]`)
			response.Header.Set("Link", `<http://api.github.localhost/next>; rel="next"`)
			return response, nil
		}
		return jsonResponse(http.StatusForbidden, `{"message":"Forbidden"}`), nil
	})
	artifacts, err := client.ListArtifacts(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12)
	if err == nil || artifacts != nil || requests != 2 {
		t.Fatalf("artifacts=%#v error=%v requests=%d", artifacts, err, requests)
	}
}

func TestValidateAssetURLRejectsUnexpectedPathOrHost(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "wrong host", url: "https://example.com/user-attachments/assets/asset-1"},
		{name: "wrong path", url: "https://github.com/assets/asset-1"},
		{name: "missing identity", url: "https://github.com/user-attachments/assets/"},
		{name: "query", url: "https://github.com/user-attachments/assets/asset-1?download=1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateAssetURL(test.url, "github.com"); err == nil {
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
	response, err := fn(request)
	if response != nil {
		response.Request = request
	}
	return response, err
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
	return &client{rest: rest, httpClient: httpClient}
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
