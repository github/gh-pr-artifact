package client

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cli/cli/v2/pkg/httpmock"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var headOID = strings.Repeat("a", 40)

func TestPullRequest(t *testing.T) {
	tests := []struct {
		name     string
		repo     ghrepo.Interface
		response httpmock.Responder
		want     *PullRequest
		wantURL  string
		wantErr  string
	}{
		{
			name: "decodes the base repository and head commit",
			repo: ghrepo.New("monalisa", "monas-cafe"),
			response: httpmock.StringResponse(`{
				"number": 142,
				"head": {"sha": "` + headOID + `", "repo": {"id": 5678}},
				"base": {"sha": "` + strings.Repeat("b", 40) + `", "repo": {"id": 1234}}
			}`),
			want:    &PullRequest{Number: 142, RepositoryID: 1234, HeadOID: headOID},
			wantURL: "https://api.github.com/repos/monalisa/monas-cafe/pulls/142",
		},
		{
			name:     "a repository on a ghe.com host",
			repo:     ghrepo.NewWithHost("monalisa", "monas-cafe", "monas-cafe.ghe.com"),
			response: httpmock.StringResponse(`{"number": 142, "head": {"sha": "` + headOID + `"}, "base": {"repo": {"id": 1234}}}`),
			want:     &PullRequest{Number: 142, RepositoryID: 1234, HeadOID: headOID},
			wantURL:  "https://api.monas-cafe.ghe.com/repos/monalisa/monas-cafe/pulls/142",
		},
		{
			name:     "an API error is returned as the API gives it",
			repo:     ghrepo.New("monalisa", "monas-cafe"),
			response: httpmock.StatusJSONResponse(404, map[string]string{"message": "Not Found"}),
			wantURL:  "https://api.github.com/repos/monalisa/monas-cafe/pulls/142",
			wantErr:  "HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			reg.Register(httpmock.REST("GET", "repos/monalisa/monas-cafe/pulls/142"), tt.response)

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, err := c.PullRequest(tt.repo, 142)

			require.Len(t, reg.Requests, 1)
			assert.Equal(t, tt.wantURL, reg.Requests[0].URL.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCurrentUser(t *testing.T) {
	tests := []struct {
		name     string
		repo     ghrepo.Interface
		response httpmock.Responder
		want     *Actor
		wantURL  string
		wantErr  string
	}{
		{
			name:     "decodes the user",
			repo:     ghrepo.New("monalisa", "monas-cafe"),
			response: httpmock.StringResponse(`{"id": 1, "login": "monalisa", "type": "User"}`),
			want:     &Actor{ID: 1, Login: "monalisa"},
			wantURL:  "https://api.github.com/user",
		},
		{
			name:     "asks the repository's host",
			repo:     ghrepo.NewWithHost("monalisa", "monas-cafe", "monas-cafe.ghe.com"),
			response: httpmock.StringResponse(`{"id": 1, "login": "monalisa"}`),
			want:     &Actor{ID: 1, Login: "monalisa"},
			wantURL:  "https://api.monas-cafe.ghe.com/user",
		},
		{
			name:     "an API error is returned as the API gives it",
			repo:     ghrepo.New("monalisa", "monas-cafe"),
			response: httpmock.StatusJSONResponse(401, map[string]string{"message": "Bad credentials"}),
			wantURL:  "https://api.github.com/user",
			wantErr:  "HTTP 401: Bad credentials (https://api.github.com/user)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			reg.Register(httpmock.REST("GET", "user"), tt.response)

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, err := c.CurrentUser(tt.repo)

			require.Len(t, reg.Requests, 1)
			assert.Equal(t, tt.wantURL, reg.Requests[0].URL.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestList(t *testing.T) {
	const listPath = "repos/monalisa/monas-cafe/pulls/142/artifacts"
	const listURL = "https://api.github.com/" + listPath
	// The API's next links name the repository by ID.
	const nextPath = "repositories/1234/pulls/142/artifacts"
	const nextURL = "https://api.github.com/" + nextPath + "?page=2&per_page=100"

	updatedAt := time.Date(2026, 11, 5, 19, 0, 0, 0, time.UTC)

	type page struct {
		path      string
		responder httpmock.Responder
	}

	tests := []struct {
		name        string
		repo        ghrepo.Interface
		commitOID   string
		limit       int
		pages       []page
		want        []Artifact
		wantNumbers []int
		wantURLs    []string
		wantErr     string
	}{
		{
			name: "decodes every field, and fills in the type and URL the API leaves out",
			repo: ghrepo.New("monalisa", "monas-cafe"),
			pages: []page{{listPath, httpmock.StringResponse(`[
				{
					"id": 42,
					"number": 1,
					"type": "embedded_html",
					"name": "visual report",
					"body": "<h1>Report</h1>",
					"commit_oid": "` + headOID + `",
					"creator": {"login": "hubot", "id": 2},
					"updated_by_actor": {"login": "monalisa", "id": 1},
					"created_at": "2026-11-05T19:00:00Z",
					"updated_at": "2026-11-05T19:00:00Z"
				},
				{
					"id": 43,
					"number": 2,
					"name": "test results",
					"body": "# Results",
					"commit_oid": null,
					"creator": null,
					"updated_by_actor": null,
					"created_at": null,
					"updated_at": null
				}
			]`)}},
			want: []Artifact{
				{
					ID:             42,
					Number:         1,
					Type:           TypeEmbeddedHTML,
					Name:           "visual report",
					Body:           "<h1>Report</h1>",
					CommitOID:      headOID,
					Creator:        &Actor{ID: 2, Login: "hubot"},
					UpdatedByActor: &Actor{ID: 1, Login: "monalisa"},
					CreatedAt:      &updatedAt,
					UpdatedAt:      &updatedAt,
					URL:            "https://github.com/monalisa/monas-cafe/pull/142/artifacts/1",
				},
				{
					ID:     43,
					Number: 2,
					Type:   TypeGeneric,
					Name:   "test results",
					Body:   "# Results",
					URL:    "https://github.com/monalisa/monas-cafe/pull/142/artifacts/2",
				},
			},
			wantURLs: []string{listURL + "?per_page=100"},
		},
		{
			name:        "no artifacts",
			repo:        ghrepo.New("monalisa", "monas-cafe"),
			pages:       []page{{listPath, artifactsPage(nil)}},
			wantNumbers: []int{},
			wantURLs:    []string{listURL + "?per_page=100"},
		},
		{
			name: "follows the next link until there is none",
			repo: ghrepo.New("monalisa", "monas-cafe"),
			pages: []page{
				{listPath, withLink(artifactsPage(numbers(1, 100)), nextURL, "next")},
				{nextPath, withLink(artifactsPage([]int{101}), "https://api.github.com/"+nextPath+"?page=1&per_page=100", "prev")},
			},
			wantNumbers: numbers(1, 101),
			wantURLs:    []string{listURL + "?per_page=100", nextURL},
		},
		{
			name:        "selects versions by commit",
			repo:        ghrepo.New("monalisa", "monas-cafe"),
			commitOID:   "all",
			pages:       []page{{listPath, artifactsPage([]int{1, 2})}},
			wantNumbers: []int{1, 2},
			wantURLs:    []string{listURL + "?commit_oid=all&per_page=100"},
		},
		{
			name:        "a limit below the page size asks for that many and doesn't follow the next link",
			repo:        ghrepo.New("monalisa", "monas-cafe"),
			limit:       2,
			pages:       []page{{listPath, withLink(artifactsPage([]int{1, 2}), nextURL, "next")}},
			wantNumbers: []int{1, 2},
			wantURLs:    []string{listURL + "?per_page=2"},
		},
		{
			name:  "a limit above the page size stops partway through a page",
			repo:  ghrepo.New("monalisa", "monas-cafe"),
			limit: 150,
			pages: []page{
				{listPath, withLink(artifactsPage(numbers(1, 100)), nextURL, "next")},
				{nextPath, withLink(artifactsPage(numbers(101, 200)), "https://api.github.com/"+nextPath+"?page=3&per_page=100", "next")},
			},
			wantNumbers: numbers(1, 150),
			wantURLs:    []string{listURL + "?per_page=100", nextURL},
		},
		{
			name:     "a repository on github.localhost gets http URLs",
			repo:     ghrepo.NewWithHost("monalisa", "monas-cafe", "github.localhost"),
			pages:    []page{{listPath, artifactsPage([]int{7})}},
			want:     []Artifact{{ID: 6607, Number: 7, Type: TypeGeneric, Name: "Artifact 7", URL: "http://github.localhost/monalisa/monas-cafe/pull/142/artifacts/7"}},
			wantURLs: []string{"http://api.github.localhost/" + listPath + "?per_page=100"},
		},
		{
			name: "an API error on a later page discards earlier pages",
			repo: ghrepo.New("monalisa", "monas-cafe"),
			pages: []page{
				{listPath, withLink(artifactsPage(numbers(1, 100)), nextURL, "next")},
				{nextPath, httpmock.StatusJSONResponse(403, map[string]string{"message": "Forbidden"})},
			},
			wantURLs: []string{listURL + "?per_page=100", nextURL},
			wantErr:  "HTTP 403: Forbidden (" + nextURL + ")",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			for _, p := range tt.pages {
				reg.Register(httpmock.REST("GET", p.path), p.responder)
			}

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, err := c.List(tt.repo, 142, tt.commitOID, tt.limit)

			var gotURLs []string
			for _, req := range reg.Requests {
				gotURLs = append(gotURLs, req.URL.String())
			}
			assert.Equal(t, tt.wantURLs, gotURLs)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			if tt.want != nil {
				assert.Equal(t, tt.want, got)
				return
			}
			gotNumbers := []int{}
			for _, a := range got {
				gotNumbers = append(gotNumbers, a.Number)
			}
			assert.Equal(t, tt.wantNumbers, gotNumbers)
		})
	}
}

func TestGet(t *testing.T) {
	const getPath = "repos/monalisa/monas-cafe/pulls/142/artifacts/7"
	const getURL = "https://api.github.com/" + getPath

	tests := []struct {
		name     string
		pages    []httpmock.Responder
		want     *ArtifactWithVersions
		wantURLs []string
		wantErr  string
	}{
		{
			name: "requests version pages until the API reports no more",
			pages: []httpmock.Responder{
				httpmock.StringResponse(`{
					"artifact": {"id": 42, "number": 7, "name": "report", "body": "new", "commit_oid": null,
						"creator": {"id": 1, "login": "monalisa"}, "updated_by_actor": {"id": 2, "login": "hubot"}},
					"versions": [{"version": 2, "name": "report", "body": "new", "commit_oid": null, "actor": {"id": 2, "login": "hubot"}}],
					"has_next_page": true
				}`),
				httpmock.StringResponse(`{
					"artifact": {"id": 42, "number": 7, "name": "ignored", "body": "ignored"},
					"versions": [{"version": 1, "name": "report", "body": "old", "commit_oid": "` + headOID + `", "actor": null}],
					"has_next_page": false
				}`),
			},
			want: &ArtifactWithVersions{
				Artifact: Artifact{
					ID:             42,
					Number:         7,
					Type:           TypeGeneric,
					Name:           "report",
					Body:           "new",
					Creator:        &Actor{ID: 1, Login: "monalisa"},
					UpdatedByActor: &Actor{ID: 2, Login: "hubot"},
					URL:            "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
				},
				Versions: []Version{
					{Version: 2, Name: "report", Body: "new", Actor: &Actor{ID: 2, Login: "hubot"}},
					{Version: 1, Name: "report", Body: "old", CommitOID: headOID},
				},
			},
			wantURLs: []string{getURL + "?page=1&per_page=100", getURL + "?page=2&per_page=100"},
		},
		{
			name: "stops at a page with no versions",
			pages: []httpmock.Responder{
				httpmock.StringResponse(`{"artifact": {"id": 42, "number": 7, "type": "generic", "name": "report"}, "versions": [], "has_next_page": true}`),
			},
			want: &ArtifactWithVersions{
				Artifact: Artifact{ID: 42, Number: 7, Type: TypeGeneric, Name: "report", URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7"},
			},
			wantURLs: []string{getURL + "?page=1&per_page=100"},
		},
		{
			name: "an API error on a later page",
			pages: []httpmock.Responder{
				httpmock.StringResponse(`{"artifact": {"id": 42, "number": 7}, "versions": [{"version": 2}], "has_next_page": true}`),
				httpmock.StatusJSONResponse(404, map[string]string{"message": "Not Found"}),
			},
			wantURLs: []string{getURL + "?page=1&per_page=100", getURL + "?page=2&per_page=100"},
			wantErr:  "HTTP 404: Not Found (" + getURL + "?page=2&per_page=100)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			for _, p := range tt.pages {
				reg.Register(httpmock.REST("GET", getPath), p)
			}

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, err := c.Get(ghrepo.New("monalisa", "monas-cafe"), 142, 7)

			var gotURLs []string
			for _, req := range reg.Requests {
				gotURLs = append(gotURLs, req.URL.String())
			}
			assert.Equal(t, tt.wantURLs, gotURLs)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDelete(t *testing.T) {
	tests := []struct {
		name       string
		identifier string
		path       string
		response   httpmock.Responder
		wantURL    string
		wantErr    string
	}{
		{
			name:       "deletes by number",
			identifier: "7",
			path:       "repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			response:   httpmock.StatusStringResponse(204, ""),
			wantURL:    "https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/7",
		},
		{
			name:       "deletes by name, escaped in the path",
			identifier: "visual report",
			path:       "repos/monalisa/monas-cafe/pulls/142/artifacts/visual%20report",
			response:   httpmock.StatusStringResponse(204, ""),
			wantURL:    "https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/visual%20report",
		},
		{
			name:       "an API error is returned as the API gives it",
			identifier: "7",
			path:       "repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			response:   httpmock.StatusJSONResponse(403, map[string]string{"message": "Forbidden"}),
			wantURL:    "https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			wantErr:    "HTTP 403: Forbidden (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/7)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			reg.Register(httpmock.REST("DELETE", tt.path), tt.response)

			c := NewArtifactClient(&http.Client{Transport: reg})
			err := c.Delete(ghrepo.New("monalisa", "monas-cafe"), 142, tt.identifier)

			require.Len(t, reg.Requests, 1)
			assert.Equal(t, tt.wantURL, reg.Requests[0].URL.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestPublish(t *testing.T) {
	const publishPath = "repos/monalisa/monas-cafe/pulls/142/artifacts/visual%20report"
	const publishURL = "https://api.github.com/" + publishPath

	tests := []struct {
		name         string
		artifactType string
		body         string
		commitOID    string
		status       int
		response     string
		want         *Artifact
		wantCreated  bool
		wantPayload  map[string]any
		wantErr      string
	}{
		{
			name:         "201 Created is a new artifact",
			artifactType: TypeGeneric,
			body:         "# Report",
			commitOID:    headOID,
			status:       201,
			response:     `{"id": 42, "number": 7, "type": "generic", "name": "visual report", "body": "# Report", "commit_oid": "` + headOID + `"}`,
			want: &Artifact{
				ID: 42, Number: 7, Type: TypeGeneric, Name: "visual report", Body: "# Report", CommitOID: headOID,
				URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
			},
			wantCreated: true,
			wantPayload: map[string]any{"type": "generic", "body": "# Report", "commit_oid": headOID},
		},
		{
			name:         "200 OK is a new version of an existing artifact",
			artifactType: TypeEmbeddedHTML,
			body:         "<h1>Report</h1>",
			commitOID:    headOID,
			status:       200,
			response:     `{"id": 42, "number": 7, "type": "embedded_html", "name": "visual report", "body": "<h1>Report</h1>", "commit_oid": "` + headOID + `"}`,
			want: &Artifact{
				ID: 42, Number: 7, Type: TypeEmbeddedHTML, Name: "visual report", Body: "<h1>Report</h1>", CommitOID: headOID,
				URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
			},
			wantPayload: map[string]any{"type": "embedded_html", "body": "<h1>Report</h1>", "commit_oid": headOID},
		},
		{
			name:         "an empty commit saves an unassociated version",
			artifactType: TypeGeneric,
			body:         "# Report",
			status:       201,
			response:     `{"id": 42, "number": 7, "name": "visual report", "body": "# Report", "commit_oid": null}`,
			want: &Artifact{
				ID: 42, Number: 7, Type: TypeGeneric, Name: "visual report", Body: "# Report",
				URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
			},
			wantCreated: true,
			wantPayload: map[string]any{"type": "generic", "body": "# Report"},
		},
		{
			name:         "an API error is returned as the API gives it",
			artifactType: TypeGeneric,
			body:         "# Report",
			status:       422,
			response:     `{"message": "Validation Failed"}`,
			wantPayload:  map[string]any{"type": "generic", "body": "# Report"},
			wantErr:      "HTTP 422: Validation Failed (" + publishURL + ")",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			reg.Register(
				httpmock.REST("PUT", publishPath),
				httpmock.RESTPayload(tt.status, tt.response, func(payload map[string]any) {
					assert.Equal(t, tt.wantPayload, payload)
				}),
			)

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, created, err := c.Publish(ghrepo.New("monalisa", "monas-cafe"), 142, tt.artifactType, "visual report", tt.body, tt.commitOID)

			require.Len(t, reg.Requests, 1)
			assert.Equal(t, publishURL, reg.Requests[0].URL.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantCreated, created)
		})
	}
}

func TestUpdate(t *testing.T) {
	commit := strings.Repeat("c", 40)
	body := "replacement"
	empty := ""

	tests := []struct {
		name        string
		identifier  string
		path        string
		body        *string
		commitOID   *string
		status      int
		response    string
		want        *Artifact
		wantPayload map[string]any
		wantErr     string
	}{
		{
			name:        "sends only the body",
			identifier:  "7",
			path:        "repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			body:        &body,
			status:      200,
			response:    `{"id": 42, "number": 7, "type": "generic", "name": "report", "body": "replacement", "commit_oid": "` + commit + `"}`,
			want:        &Artifact{ID: 42, Number: 7, Type: TypeGeneric, Name: "report", Body: body, CommitOID: commit, URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7"},
			wantPayload: map[string]any{"body": body},
		},
		{
			name:        "sends only the commit, by name",
			identifier:  "test results",
			path:        "repos/monalisa/monas-cafe/pulls/142/artifacts/test%20results",
			commitOID:   &commit,
			status:      200,
			response:    `{"id": 43, "number": 8, "name": "test results", "body": "# Results", "commit_oid": "` + commit + `"}`,
			want:        &Artifact{ID: 43, Number: 8, Type: TypeGeneric, Name: "test results", Body: "# Results", CommitOID: commit, URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/8"},
			wantPayload: map[string]any{"commit_oid": commit},
		},
		{
			name:        "sends an empty body and commit rather than leaving them out",
			identifier:  "7",
			path:        "repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			body:        &empty,
			commitOID:   &empty,
			status:      200,
			response:    `{"id": 42, "number": 7, "type": "generic", "name": "report", "body": "", "commit_oid": null}`,
			want:        &Artifact{ID: 42, Number: 7, Type: TypeGeneric, Name: "report", URL: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7"},
			wantPayload: map[string]any{"body": "", "commit_oid": ""},
		},
		{
			name:        "an API error is returned as the API gives it",
			identifier:  "7",
			path:        "repos/monalisa/monas-cafe/pulls/142/artifacts/7",
			body:        &body,
			status:      404,
			response:    `{"message": "Not Found"}`,
			wantPayload: map[string]any{"body": body},
			wantErr:     "HTTP 404: Not Found (https://api.github.com/repos/monalisa/monas-cafe/pulls/142/artifacts/7)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			reg.Register(
				httpmock.REST("PATCH", tt.path),
				httpmock.RESTPayload(tt.status, tt.response, func(payload map[string]any) {
					assert.Equal(t, tt.wantPayload, payload)
				}),
			)

			c := NewArtifactClient(&http.Client{Transport: reg})
			got, err := c.Update(ghrepo.New("monalisa", "monas-cafe"), 142, tt.identifier, tt.body, tt.commitOID)

			require.Len(t, reg.Requests, 1)
			assert.Equal(t, "https://api.github.com/"+tt.path, reg.Requests[0].URL.String())
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestURL(t *testing.T) {
	tests := []struct {
		name string
		repo ghrepo.Interface
		want string
	}{
		{
			name: "github.com",
			repo: ghrepo.New("monalisa", "monas-cafe"),
			want: "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
		},
		{
			name: "a ghe.com host",
			repo: ghrepo.NewWithHost("monalisa", "monas-cafe", "monas-cafe.ghe.com"),
			want: "https://monas-cafe.ghe.com/monalisa/monas-cafe/pull/142/artifacts/7",
		},
		{
			name: "github.localhost is served over http",
			repo: ghrepo.NewWithHost("monalisa", "monas-cafe", "github.localhost"),
			want: "http://github.localhost/monalisa/monas-cafe/pull/142/artifacts/7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, URL(tt.repo, 142, 7))
		})
	}
}

// artifactsPage responds with a page holding an artifact for each number.
func artifactsPage(artifactNumbers []int) httpmock.Responder {
	page := make([]map[string]any, 0, len(artifactNumbers))
	for _, n := range artifactNumbers {
		page = append(page, map[string]any{
			"id":     6600 + n,
			"number": n,
			"type":   "generic",
			"name":   fmt.Sprintf("Artifact %d", n),
		})
	}
	return httpmock.JSONResponse(page)
}

// withLink adds a Link header with one relation to a response.
func withLink(responder httpmock.Responder, url, rel string) httpmock.Responder {
	return httpmock.WithHeader(responder, "Link", fmt.Sprintf("<%s>; rel=%q", url, rel))
}

// numbers returns the numbers from first to last.
func numbers(first, last int) []int {
	n := make([]int, 0, last-first+1)
	for i := first; i <= last; i++ {
		n = append(n, i)
	}
	return n
}
