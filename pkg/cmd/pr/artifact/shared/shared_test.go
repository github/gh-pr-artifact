package shared

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/cli/v2/pkg/cmdutil"
	"github.com/cli/cli/v2/pkg/httpmock"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientFunc(t *testing.T) {
	tests := []struct {
		name       string
		httpClient func() (*http.Client, error)
		wantErr    string
	}{
		{
			name:       "creates a client",
			httpClient: func() (*http.Client, error) { return &http.Client{}, nil },
		},
		{
			name:       "returns the HTTP client's error",
			httpClient: func() (*http.Client, error) { return nil, errors.New("no token") },
			wantErr:    "no token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &factory.Factory{HttpClient: tt.httpClient}

			c, err := ClientFunc(f)()

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, c)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, c)
		})
	}
}

func TestParsePullArg(t *testing.T) {
	tests := []struct {
		name              string
		arg               string
		wantNumber        int
		wantRepo          string
		wantBaseRepoCalls int
		wantErr           string
	}{
		{
			name:              "a number uses the base repository",
			arg:               "12",
			wantNumber:        12,
			wantRepo:          "github.com/OWNER/REPO",
			wantBaseRepoCalls: 1,
		},
		{
			name:       "a pull request URL names its repository and wins over the base repository",
			arg:        "https://github.com/octo/project/pull/12",
			wantNumber: 12,
			wantRepo:   "github.com/octo/project",
		},
		{
			name:       "a pull request URL on a ghe.com host, with a trailing slash",
			arg:        "https://acme.ghe.com/octo/project/pull/42/",
			wantNumber: 42,
			wantRepo:   "acme.ghe.com/octo/project",
		},
		{
			name:    "an issue URL",
			arg:     "https://github.com/octo/project/issues/42",
			wantErr: `invalid pull request URL: "https://github.com/octo/project/issues/42"`,
		},
		{
			name:    "a URL that goes on past its pull request number",
			arg:     "https://github.com/octo/project/pull/42/files",
			wantErr: `invalid pull request URL: "https://github.com/octo/project/pull/42/files"`,
		},
		{
			name:    "pull request 0 in a URL",
			arg:     "https://github.com/octo/project/pull/0",
			wantErr: `invalid pull request URL: "https://github.com/octo/project/pull/0"`,
		},
		{
			name:    "a URL without a host",
			arg:     "https:///octo/project/pull/42",
			wantErr: `invalid pull request URL: "https:///octo/project/pull/42"`,
		},
		{
			name:    "pull request 0",
			arg:     "0",
			wantErr: `invalid pull request number or URL: "0"`,
		},
		{
			name:    "neither a number nor a URL",
			arg:     "report",
			wantErr: `invalid pull request number or URL: "report"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseRepoCalls := 0
			baseRepo := func() (ghrepo.Interface, error) {
				baseRepoCalls++
				return ghrepo.New("OWNER", "REPO"), nil
			}

			number, repoFunc, err := ParsePullArg(tt.arg, baseRepo)

			assert.Equal(t, 0, baseRepoCalls, "the base repository is resolved later, by the run function")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantNumber, number)
			repo, err := repoFunc()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, repo.RepoHost()+"/"+ghrepo.FullName(repo))
			assert.Equal(t, tt.wantBaseRepoCalls, baseRepoCalls)
		})
	}
}

func TestParseArtifactArgs(t *testing.T) {
	const (
		reportURL  = "https://github.com/octo/project/pull/12/artifacts/7"
		resultsURL = "https://github.com/octo/project/pull/12/artifacts/8"
		otherURL   = "https://github.com/octo/project/pull/13/artifacts/1"
	)

	tests := []struct {
		name              string
		args              []string
		numbersOnly       bool
		wantPull          int
		wantRepo          string
		wantIDs           []Identifier
		wantBaseRepoCalls int
		wantErr           string
	}{
		{
			name:              "a pull request, then numbers and names in argument order",
			args:              []string{"12", "8", "test results", "7"},
			wantPull:          12,
			wantRepo:          "github.com/OWNER/REPO",
			wantIDs:           []Identifier{{Number: 8}, {Name: "test results"}, {Number: 7}},
			wantBaseRepoCalls: 1,
		},
		{
			name:     "a pull request URL names its repository",
			args:     []string{"https://github.com/octo/project/pull/12", "report"},
			wantPull: 12,
			wantRepo: "github.com/octo/project",
			wantIDs:  []Identifier{{Name: "report"}},
		},
		{
			name:              "only ASCII digits make a number",
			args:              []string{"12", "007", "7a", "#7", "-7"},
			wantPull:          12,
			wantRepo:          "github.com/OWNER/REPO",
			wantIDs:           []Identifier{{Number: 7}, {Name: "7a"}, {Name: "#7"}, {Name: "-7"}},
			wantBaseRepoCalls: 1,
		},
		{
			name:              "without names, numbers",
			args:              []string{"12", "7", "8"},
			numbersOnly:       true,
			wantPull:          12,
			wantRepo:          "github.com/OWNER/REPO",
			wantIDs:           []Identifier{{Number: 7}, {Number: 8}},
			wantBaseRepoCalls: 1,
		},
		{
			name:        "without names, a name",
			args:        []string{"12", "7", "report"},
			numbersOnly: true,
			wantErr:     `invalid artifact number: "report"`,
		},
		{
			name:    "an artifact URL after a pull request",
			args:    []string{"12", reportURL},
			wantErr: `invalid artifact number or name: "https://github.com/octo/project/pull/12/artifacts/7"`,
		},
		{
			name:    "artifact 0",
			args:    []string{"12", "0"},
			wantErr: `invalid artifact number: "0"`,
		},
		{
			name:    "a blank name",
			args:    []string{"12", " "},
			wantErr: "artifact name cannot be blank",
		},
		{
			name:    "a repeated number",
			args:    []string{"12", "7", "8", "7"},
			wantErr: "duplicate artifact number: 7",
		},
		{
			name:    "a repeated number, written differently",
			args:    []string{"12", "7", "07"},
			wantErr: "duplicate artifact number: 7",
		},
		{
			name:    "a repeated name",
			args:    []string{"12", "report", "report"},
			wantErr: `duplicate artifact name: "report"`,
		},
		{
			name:    "a pull request number alone names no artifact",
			args:    []string{"12"},
			wantErr: MissingArtifactMessage,
		},
		{
			name:    "a pull request URL alone names no artifact",
			args:    []string{"https://github.com/octo/project/pull/12"},
			wantErr: MissingArtifactMessage,
		},
		{
			name:    "a pull request argument that isn't one",
			args:    []string{"report", "7"},
			wantErr: `invalid pull request number or URL: "report"`,
		},
		{
			name:     "an artifact URL names its repository, pull request and number",
			args:     []string{reportURL},
			wantPull: 12,
			wantRepo: "github.com/octo/project",
			wantIDs:  []Identifier{{Number: 7}},
		},
		{
			name:     "artifact URLs on one pull request, in argument order",
			args:     []string{resultsURL, reportURL},
			wantPull: 12,
			wantRepo: "github.com/octo/project",
			wantIDs:  []Identifier{{Number: 8}, {Number: 7}},
		},
		{
			name:     "an artifact URL on a ghe.com host, with a trailing slash",
			args:     []string{"https://acme.ghe.com/team/app/pull/3/artifacts/5/"},
			wantPull: 3,
			wantRepo: "acme.ghe.com/team/app",
			wantIDs:  []Identifier{{Number: 5}},
		},
		{
			name:     "an http artifact URL, whose query and fragment are ignored",
			args:     []string{"http://github.localhost/octo/project/pull/12/artifacts/7?version=2#top"},
			wantPull: 12,
			wantRepo: "github.localhost/octo/project",
			wantIDs:  []Identifier{{Number: 7}},
		},
		{
			name:     "the repository's case doesn't make another pull request",
			args:     []string{reportURL, "https://github.com/Octo/Project/pull/12/artifacts/8"},
			wantPull: 12,
			wantRepo: "github.com/octo/project",
			wantIDs:  []Identifier{{Number: 7}, {Number: 8}},
		},
		{
			name:        "artifact URLs are numbers even without names",
			args:        []string{reportURL},
			numbersOnly: true,
			wantPull:    12,
			wantRepo:    "github.com/octo/project",
			wantIDs:     []Identifier{{Number: 7}},
		},
		{
			name:    "artifact URLs on different pull requests",
			args:    []string{reportURL, otherURL},
			wantErr: "artifact URLs must all be on the same pull request",
		},
		{
			name:    "artifact URLs in different repositories",
			args:    []string{reportURL, "https://github.com/octo/other/pull/12/artifacts/8"},
			wantErr: "artifact URLs must all be on the same pull request",
		},
		{
			name:    "artifact URLs on different hosts",
			args:    []string{reportURL, "https://acme.ghe.com/octo/project/pull/12/artifacts/8"},
			wantErr: "artifact URLs must all be on the same pull request",
		},
		{
			name:    "a repeated artifact URL",
			args:    []string{reportURL, resultsURL, reportURL},
			wantErr: "duplicate artifact number: 7",
		},
		{
			name:    "an artifact URL followed by a number",
			args:    []string{reportURL, "8"},
			wantErr: `invalid artifact URL: "8"`,
		},
		{
			name:    "a pull request URL that goes on past its number is read as an artifact URL",
			args:    []string{"https://github.com/octo/project/pull/12/files", "7"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/pull/12/files"`,
		},
		{
			name:    "a mistyped artifact URL isn't read as its pull request",
			args:    []string{"https://github.com/octo/project/pull/12/artifacts/seven"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/pull/12/artifacts/seven"`,
		},
		{
			name:    "an artifact on an issue",
			args:    []string{"https://github.com/octo/project/issues/12/artifacts/7"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/issues/12/artifacts/7"`,
		},
		{
			name:    "a path that goes on past the artifact number",
			args:    []string{"https://github.com/octo/project/pull/12/artifacts/7/edit"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/pull/12/artifacts/7/edit"`,
		},
		{
			name:    "artifact 0 in a URL",
			args:    []string{"https://github.com/octo/project/pull/12/artifacts/0"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/pull/12/artifacts/0"`,
		},
		{
			name:    "pull request 0 in an artifact URL",
			args:    []string{"https://github.com/octo/project/pull/0/artifacts/7"},
			wantErr: `invalid artifact URL: "https://github.com/octo/project/pull/0/artifacts/7"`,
		},
		{
			name:    "an artifact URL without a host",
			args:    []string{"https:///octo/project/pull/12/artifacts/7"},
			wantErr: `invalid artifact URL: "https:///octo/project/pull/12/artifacts/7"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseRepoCalls := 0
			baseRepo := func() (ghrepo.Interface, error) {
				baseRepoCalls++
				return ghrepo.New("OWNER", "REPO"), nil
			}

			pull, repoFunc, ids, err := ParseArtifactArgs(tt.args, baseRepo, !tt.numbersOnly)

			assert.Equal(t, 0, baseRepoCalls, "the base repository is resolved later, by the run function")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantPull, pull)
			assert.Equal(t, tt.wantIDs, ids)
			repo, err := repoFunc()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, repo.RepoHost()+"/"+ghrepo.FullName(repo))
			assert.Equal(t, tt.wantBaseRepoCalls, baseRepoCalls)
		})
	}
}

func TestParseArtifactArg(t *testing.T) {
	const reportURL = "https://github.com/octo/project/pull/12/artifacts/7"

	tests := []struct {
		name              string
		args              []string
		numbersOnly       bool
		wantPull          int
		wantRepo          string
		wantID            Identifier
		wantBaseRepoCalls int
		wantErr           string
	}{
		{
			name:              "a pull request and a number",
			args:              []string{"12", "7"},
			wantPull:          12,
			wantRepo:          "github.com/OWNER/REPO",
			wantID:            Identifier{Number: 7},
			wantBaseRepoCalls: 1,
		},
		{
			name:              "a pull request and a name",
			args:              []string{"12", "test results"},
			wantPull:          12,
			wantRepo:          "github.com/OWNER/REPO",
			wantID:            Identifier{Name: "test results"},
			wantBaseRepoCalls: 1,
		},
		{
			name:        "without names, a name",
			args:        []string{"12", "test results"},
			numbersOnly: true,
			wantErr:     `invalid artifact number: "test results"`,
		},
		{
			name:     "an artifact URL",
			args:     []string{reportURL},
			wantPull: 12,
			wantRepo: "github.com/octo/project",
			wantID:   Identifier{Number: 7},
		},
		{
			name:    "two artifacts",
			args:    []string{"12", "7", "8"},
			wantErr: "too many arguments",
		},
		{
			name:    "an artifact URL and anything else is too many, before it's read",
			args:    []string{reportURL, "8"},
			wantErr: "too many arguments",
		},
		{
			name:    "a pull request alone",
			args:    []string{"12"},
			wantErr: MissingArtifactMessage,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseRepoCalls := 0
			baseRepo := func() (ghrepo.Interface, error) {
				baseRepoCalls++
				return ghrepo.New("OWNER", "REPO"), nil
			}

			pull, repoFunc, id, err := ParseArtifactArg(tt.args, baseRepo, !tt.numbersOnly)

			assert.Equal(t, 0, baseRepoCalls, "the base repository is resolved later, by the run function")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantPull, pull)
			assert.Equal(t, tt.wantID, id)
			repo, err := repoFunc()
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, repo.RepoHost()+"/"+ghrepo.FullName(repo))
			assert.Equal(t, tt.wantBaseRepoCalls, baseRepoCalls)
		})
	}
}

func TestFindVersion(t *testing.T) {
	report := &client.ArtifactWithVersions{
		Artifact: client.Artifact{Number: 7, Type: client.TypeGeneric, Name: "report", Body: "# Report v3"},
		Versions: []client.Version{
			{Version: 3, Name: "report", Body: "# Report v3"},
			{Version: 2, Name: "report", Body: "# Report v2"},
			{Version: 1, Name: "report", Body: "# Report"},
		},
	}
	listed := &client.ArtifactWithVersions{
		Artifact: client.Artifact{Number: 8, Type: client.TypeGeneric, Name: "test results"},
	}

	tests := []struct {
		name     string
		artifact *client.ArtifactWithVersions
		number   int
		want     *client.Version
		wantErr  string
	}{
		{
			name:     "0 means the current version",
			artifact: report,
			number:   0,
		},
		{
			name:     "the newest version's number means the current version",
			artifact: report,
			number:   3,
		},
		{
			name:     "an earlier version",
			artifact: report,
			number:   1,
			want:     &client.Version{Version: 1, Name: "report", Body: "# Report"},
		},
		{
			name:     "a version the API didn't return",
			artifact: report,
			number:   99,
			wantErr:  "version 99 not found for artifact 7",
		},
		{
			name:     "0 without an edit history",
			artifact: listed,
			number:   0,
		},
		{
			name:     "a version without an edit history",
			artifact: listed,
			number:   1,
			wantErr:  "version 1 not found for artifact 8",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FindVersion(tt.artifact, tt.number)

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

func TestCheckType(t *testing.T) {
	tests := []struct {
		name         string
		artifactType string
		wantErr      string
	}{
		{
			name:         "generic",
			artifactType: client.TypeGeneric,
		},
		{
			name:         "embedded_html",
			artifactType: client.TypeEmbeddedHTML,
		},
		{
			name:         "a type this version doesn't know",
			artifactType: "plan",
			wantErr:      `artifact 7 has type "plan", which this version of gh pr-artifact doesn't support; upgrade it`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckType(client.Artifact{Number: 7, Type: tt.artifactType, Name: "report"})

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateCommit(t *testing.T) {
	const (
		oidErr          = "`--commit` must be a full 40 or 64 character lowercase hex OID"
		oidOrSelectsErr = "`--commit` must be a full 40 or 64 character lowercase hex OID, current, or all"
	)

	tests := []struct {
		name           string
		value          string
		allowSelectors bool
		wantErr        string
	}{
		{name: "empty", value: ""},
		{name: "a SHA-1 OID", value: strings.Repeat("a", 40)},
		{name: "a SHA-256 OID", value: strings.Repeat("b", 64)},
		{name: "current with selectors", value: "current", allowSelectors: true},
		{name: "all with selectors", value: "all", allowSelectors: true},
		{name: "current without selectors", value: "current", wantErr: oidErr},
		{name: "an abbreviated OID", value: "abc1234", wantErr: oidErr},
		{name: "an uppercase OID", value: strings.Repeat("A", 40), wantErr: oidErr},
		{name: "an OID of another length", value: strings.Repeat("a", 41), wantErr: oidErr},
		{name: "a branch name with selectors", value: "main", allowSelectors: true, wantErr: oidOrSelectsErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateCommit(tt.value, tt.allowSelectors)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				var flagErr *cmdutil.FlagError
				assert.ErrorAs(t, err, &flagErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNewUploader(t *testing.T) {
	pull := &client.PullRequest{Number: 12, RepositoryID: 1234}

	tests := []struct {
		name          string
		githubActions string
		codespaces    string
		githubToken   string
		ghToken       string
		repo          ghrepo.Interface
		httpErr       error
		wantReserve   bool
		wantErr       string
	}{
		{
			name:          "in GitHub Actions on github.com, reserves each upload for the pull request",
			githubActions: "true",
			repo:          ghrepo.New("octo", "project"),
			wantReserve:   true,
		},
		{
			name: "outside GitHub Actions, uploads without a reservation",
			repo: ghrepo.New("octo", "project"),
		},
		{
			name:          "in GitHub Actions on a ghe.com host, uploads without a reservation",
			githubActions: "true",
			repo:          ghrepo.NewWithHost("octo", "project", "acme.ghe.com"),
		},
		{
			name:          "GITHUB_ACTIONS other than true isn't GitHub Actions",
			githubActions: "1",
			repo:          ghrepo.New("octo", "project"),
		},
		{
			name:        "in a codespace on github.com with its GITHUB_TOKEN, reserves each upload for the pull request",
			codespaces:  "true",
			githubToken: "ghu_codespace",
			repo:        ghrepo.New("octo", "project"),
			wantReserve: true,
		},
		{
			name:        "in a codespace with its token copied to GH_TOKEN and no GITHUB_TOKEN, reserves each upload for the pull request",
			codespaces:  "true",
			ghToken:     "ghu_codespace",
			repo:        ghrepo.New("octo", "project"),
			wantReserve: true,
		},
		{
			name:        "in a codespace with a personal access token in GH_TOKEN, uploads without a reservation",
			codespaces:  "true",
			githubToken: "ghu_codespace",
			ghToken:     "ghp_personal",
			repo:        ghrepo.New("octo", "project"),
		},
		{
			name:        "outside a codespace with a GitHub App user token, uploads without a reservation",
			githubToken: "ghu_app_user",
			repo:        ghrepo.New("octo", "project"),
		},
		{
			name:        "in a codespace on a ghe.com host, uploads without a reservation",
			codespaces:  "true",
			githubToken: "ghu_codespace",
			repo:        ghrepo.NewWithHost("octo", "project", "acme.ghe.com"),
		},
		{
			name:    "the HTTP client's error",
			repo:    ghrepo.New("octo", "project"),
			httpErr: errors.New("no token"),
			wantErr: "no token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", tt.githubActions)
			t.Setenv("CODESPACES", tt.codespaces)
			t.Setenv("GH_TOKEN", tt.ghToken)
			t.Setenv("GITHUB_TOKEN", tt.githubToken)
			assets := attachments.NewTestAssets(t, "shot.png")
			reg := &httpmock.Registry{}
			defer reg.Verify(t)
			if tt.wantErr == "" {
				if tt.wantReserve {
					reg.Register(
						httpmock.REST("POST", "repositories/1234/pulls/12/artifacts/attachment-uploads"),
						httpmock.RESTPayload(201, `{"upload_token": "grant-token"}`, func(payload map[string]any) {
							assert.Equal(t, "shot.png", payload["name"])
						}),
					)
				}
				attachments.StubUploadToHost(t, reg, "uploads."+tt.repo.RepoHost(), 1234, "shot.png", 201,
					`{"url": "https://`+tt.repo.RepoHost()+`/user-attachments/assets/AAA"}`)
			}
			httpClient := func() (*http.Client, error) {
				if tt.httpErr != nil {
					return nil, tt.httpErr
				}
				return &http.Client{Transport: reg}, nil
			}

			uploader, err := NewUploader(httpClient, tt.repo, pull)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, uploader)
				return
			}
			require.NoError(t, err)
			_, _, err = uploader.UploadAndAttach(context.Background(), "", "", assets)
			require.NoError(t, err)

			upload := reg.Requests[len(reg.Requests)-1]
			if tt.wantReserve {
				require.Len(t, reg.Requests, 2)
				assert.Equal(t, "grant-token", upload.URL.Query().Get("upload_token"))
				return
			}
			require.Len(t, reg.Requests, 1)
			assert.False(t, upload.URL.Query().Has("upload_token"))
		})
	}
}
