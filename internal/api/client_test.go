package api

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestUploadAttachmentUsesRepositoryScopedUserAssetEndpoint(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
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
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["type"] != ArtifactTypeGeneric {
			t.Fatalf("unexpected artifact type payload: %#v", payload)
		}
		return jsonResponse(http.StatusOK, `{"id":42,"number":7,"type":"generic","name":"visual report","body":"body","commit_oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), nil
	})

	artifact, err := client.PutArtifact(
		context.Background(),
		repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"},
		PullRequest{Number: 12},
		"visual report",
		"body",
		strings.Repeat("a", 40),
		ArtifactTypeGeneric,
	)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Number != 7 || artifact.Type != ArtifactTypeGeneric {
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
		ArtifactTypeGeneric,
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
			response := jsonResponse(http.StatusOK, `[{"id":42,"number":1,"name":"report","body":"first","commit_oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","updated_at":"2026-11-05T19:00:00Z"}]`)
			response.Header.Set("Link", `<http://api.github.localhost/repositories/99/pulls/12/artifacts?per_page=100&page=2>; rel="next"`)
			return response, nil
		case 2:
			response := jsonResponse(http.StatusOK, `[{"id":43,"number":2,"name":"report","body":"second","commit_oid":null,"updated_at":null}]`)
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
		ListOptions{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || len(artifacts) != 2 || artifacts[0].Number != 1 || artifacts[1].Number != 2 || artifacts[1].Body != "second" {
		t.Fatalf("unexpected listing after %d requests: %#v", requests, artifacts)
	}
	if artifacts[0].UpdatedAt == nil || artifacts[0].UpdatedAt.Format(time.RFC3339) != "2026-11-05T19:00:00Z" || artifacts[1].UpdatedAt != nil || artifacts[1].CommitOID != "" {
		t.Fatalf("unexpected timestamps or unassociated commit: %#v", artifacts)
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
			artifacts, err := client.ListArtifacts(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12, ListOptions{})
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
	artifacts, err := client.ListArtifacts(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12, ListOptions{})
	if err == nil || artifacts != nil || requests != 2 {
		t.Fatalf("artifacts=%#v error=%v requests=%d", artifacts, err, requests)
	}
}

func TestListArtifactsSelectsCommitAndStopsAtLimit(t *testing.T) {
	requests := 0
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		query := request.URL.Query()
		if query.Get("commit_oid") != "all" || query.Get("per_page") != "2" || query.Get("page") != "1" {
			t.Fatalf("unexpected query: %v", query)
		}
		response := jsonResponse(http.StatusOK, `[{"number":1},{"number":2}]`)
		response.Header.Set("Link", `<http://api.github.localhost/next>; rel="next"`)
		return response, nil
	})
	artifacts, err := client.ListArtifacts(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12, ListOptions{CommitOID: "all", Limit: 2})
	if err != nil || len(artifacts) != 2 || requests != 1 {
		t.Fatalf("artifacts=%#v error=%v requests=%d", artifacts, err, requests)
	}
}

func TestPutArtifactUnassociatedAndCreatedStatus(t *testing.T) {
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if _, exists := payload["commit_oid"]; exists || payload["body"] != "body" || payload["type"] != ArtifactTypeGeneric {
			t.Fatalf("unexpected payload: %#v", payload)
		}
		return jsonResponse(http.StatusCreated, `{"id":42,"number":7,"name":"report","body":"body","commit_oid":null}`), nil
	})
	artifact, err := client.PutArtifact(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, PullRequest{Number: 12}, "report", "body", "", ArtifactTypeGeneric)
	if err != nil || !artifact.Created || artifact.CommitOID != "" {
		t.Fatalf("artifact=%#v error=%v", artifact, err)
	}
}

func TestUploadAttachmentReservesGrantInActions(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "file bytes"); err != nil {
		t.Fatal(err)
	}

	asset := testAsset(t, "shot.png")
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "api.github.localhost" {
			if request.Method != http.MethodPost || request.URL.Path != "/repositories/99/pulls/12/artifacts/attachment-uploads" {
				t.Fatalf("unexpected reservation request: %s %s", request.Method, request.URL)
			}
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if payload["name"] != "shot.png" || payload["size"] != float64(10) || payload["content_type"] != "image/png" {
				t.Fatalf("unexpected reservation payload: %#v", payload)
			}
			return jsonResponse(http.StatusCreated, `{"upload_token":"grant-token","asset_guid":"asset-guid","expires_at":"2026-11-24T13:00:00Z"}`), nil
		}
		if request.URL.Host != "uploads.github.com" || request.URL.Query().Get("upload_token") != "grant-token" || request.URL.Query().Get("repository_id") != "99" {
			t.Fatalf("unexpected upload request: %s", request.URL)
		}
		return jsonResponse(http.StatusCreated, `{"url":"https://github.com/user-attachments/assets/asset-guid"}`), nil
	})
	got, err := client.UploadAttachment(context.Background(), repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, PullRequest{Number: 12, RepositoryID: 99}, asset)
	if err != nil || got != "https://github.com/user-attachments/assets/asset-guid" {
		t.Fatalf("url=%q error=%v", got, err)
	}
}

func TestPutArtifactRetriesServiceUnavailable(t *testing.T) {
	requests := 0
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			response := jsonResponse(http.StatusServiceUnavailable, `{"message":"temporary failure"}`)
			response.Header.Set("Retry-After", "0")
			return response, nil
		}
		return jsonResponse(http.StatusOK, `{"id":42,"number":7,"type":"embedded_html","name":"report","body":"<h1>Hi</h1>","commit_oid":null}`), nil
	})
	artifact, err := client.PutArtifact(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, PullRequest{Number: 12}, "report", "<h1>Hi</h1>", "", ArtifactTypeEmbeddedHTML)
	if err != nil || artifact.Type != ArtifactTypeEmbeddedHTML || requests != 2 {
		t.Fatalf("artifact=%#v error=%v requests=%d", artifact, err, requests)
	}
}
func TestUploadAttachmentDoesNotExposeGrantWhenUploadFails(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Chdir(t.TempDir())
	if err := osWriteFile("shot.png", "file bytes"); err != nil {
		t.Fatal(err)
	}
	asset := testAsset(t, "shot.png")
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "api.github.localhost" {
			return jsonResponse(http.StatusCreated, `{"upload_token":"secret-grant","asset_guid":"asset-guid","expires_at":"2026-11-24T13:00:00Z"}`), nil
		}
		return jsonResponse(http.StatusForbidden, `{"message":"secret-grant was rejected"}`), nil
	})
	_, err := client.UploadAttachment(context.Background(), repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, PullRequest{Number: 12, RepositoryID: 99}, asset)
	if err == nil || strings.Contains(err.Error(), "secret-grant") {
		t.Fatalf("expected a sanitized upload error, got %v", err)
	}
}

func TestCurrentUser(t *testing.T) {
	for _, tt := range []struct {
		body    string
		wantErr bool
	}{
		{body: `{"id":1,"login":"octo"}`},
		{body: `{"login":"octo"}`, wantErr: true},
	} {
		client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet || request.URL.Path != "/user" {
				t.Fatalf("unexpected identity request: %s %s", request.Method, request.URL)
			}
			return jsonResponse(http.StatusOK, tt.body), nil
		})
		actor, err := client.CurrentUser(context.Background())
		if (err != nil) != tt.wantErr || (!tt.wantErr && actor.ID != 1) {
			t.Fatalf("actor=%#v error=%v", actor, err)
		}
	}
}

func TestDeleteArtifact(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusAccepted, http.StatusForbidden} {
		client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodDelete || request.URL.EscapedPath() != "/repos/octo/project/pulls/12/artifacts/visual%20report" {
				t.Fatalf("unexpected delete: %s %s", request.Method, request.URL)
			}
			return jsonResponse(status, `{"message":"Forbidden"}`), nil
		})
		err := client.DeleteArtifact(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12, "visual report")
		if (err == nil) != (status == http.StatusNoContent) {
			t.Fatalf("status=%d error=%v", status, err)
		}
	}
}

func TestGetArtifactFollowsVersionPages(t *testing.T) {
	requests := 0
	client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		if request.Method != http.MethodGet || request.URL.Path != "/repos/octo/project/pulls/12/artifacts/7" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
		}
		if got, want := request.URL.RawQuery, fmt.Sprintf("per_page=100&page=%d", requests); got != want {
			t.Fatalf("query %q, want %q", got, want)
		}
		if requests == 1 {
			return jsonResponse(http.StatusOK, `{"artifact":{"id":42,"number":7,"name":"report","body":"new","commit_oid":null,"creator":{"id":1,"login":"octo"},"updated_by_actor":{"id":2,"login":"hubot"}},"versions":[{"version":2,"name":"report","body":"new","commit_oid":null,"actor":{"id":2,"login":"hubot"}}],"has_next_page":true}`), nil
		}
		return jsonResponse(http.StatusOK, `{"artifact":{"id":42,"number":7},"versions":[{"version":1,"name":"report","body":"old","commit_oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","actor":null}],"has_next_page":false}`), nil
	})
	artifact, err := client.GetArtifact(context.Background(), repository.Repository{Host: "github.localhost", Owner: "octo", Name: "project"}, 12, 7)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || artifact.Body != "new" || artifact.Type != ArtifactTypeGeneric || artifact.UpdatedByActor.Login != "hubot" ||
		artifact.URL != "http://github.localhost/octo/project/pull/12/artifacts/7" {
		t.Fatalf("unexpected artifact after %d requests: %#v", requests, artifact)
	}
	if len(artifact.Versions) != 2 || artifact.Versions[1].Version != 1 || artifact.Versions[1].CommitOID != strings.Repeat("a", 40) || artifact.Versions[1].Actor != nil {
		t.Fatalf("unexpected versions: %#v", artifact.Versions)
	}
}

func TestUpdateArtifactSendsOnlyChangedFields(t *testing.T) {
	commit := strings.Repeat("c", 40)
	body := "replacement"
	for _, tt := range []struct {
		update ArtifactUpdate
		want   string
	}{
		{update: ArtifactUpdate{Body: &body}, want: `{"body":"replacement"}`},
		{update: ArtifactUpdate{CommitOID: &commit}, want: `{"commit_oid":"` + commit + `"}`},
	} {
		client := newTestClient(t, func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPatch || request.URL.Path != "/repos/octo/project/pulls/12/artifacts/7" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			payload, _ := io.ReadAll(request.Body)
			if string(payload) != tt.want {
				t.Fatalf("payload %s, want %s", payload, tt.want)
			}
			return jsonResponse(http.StatusOK, `{"id":42,"number":7,"type":"generic","name":"report","body":"replacement","commit_oid":"`+commit+`"}`), nil
		})
		artifact, err := client.UpdateArtifact(context.Background(), repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}, 12, "7", tt.update)
		if err != nil || artifact.Number != 7 || artifact.URL != "https://github.com/octo/project/pull/12/artifacts/7" {
			t.Fatalf("artifact=%#v error=%v", artifact, err)
		}
	}
}

func TestUpdateArtifactRejectsMismatchedResponse(t *testing.T) {
	body := "replacement"
	client := newTestClient(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"id":43,"number":8,"name":"report","body":"replacement"}`), nil
	})
	repo := repository.Repository{Host: "github.com", Owner: "octo", Name: "project"}
	_, err := client.UpdateArtifact(context.Background(), repo, 12, "7", ArtifactUpdate{Body: &body})
	if err == nil || err.Error() != "the server updated artifact 8 instead of 7" {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = client.UpdateArtifact(context.Background(), repo, 12, "test results", ArtifactUpdate{Body: &body})
	if err == nil || err.Error() != `the server updated artifact "report" instead of "test results"` {
		t.Fatalf("unexpected error: %v", err)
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
