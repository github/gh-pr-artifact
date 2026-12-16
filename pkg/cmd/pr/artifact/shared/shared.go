package shared

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cli/cli/v2/pkg/cmdutil"
	ghauth "github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/factory"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/github/gh-pr-artifact/pkg/cmd/pr/artifact/client"
)

// ClientFunc returns a function that creates an ArtifactClient from the
// factory's HTTP client. Commands store it in their options and call it from
// their run function.
func ClientFunc(f *factory.Factory) func() (client.ArtifactClient, error) {
	return func() (client.ArtifactClient, error) {
		httpClient, err := f.HttpClient()
		if err != nil {
			return nil, err
		}
		return client.NewArtifactClient(httpClient), nil
	}
}

// pullURLPath matches the path of a pull request's page on GitHub.
var pullURLPath = regexp.MustCompile(`^/([^/]+)/([^/]+)/pull/(\d+)/?$`)

// ParsePullArg reads a {<pull-request-number> | <pull-request-url>} argument,
// and returns the pull request number and the function that resolves its
// repository. A URL names its own repository, so it works outside any
// repository and wins over baseRepo. A number uses baseRepo, which is not
// called here, so -R and GH_REPO still apply.
func ParsePullArg(arg string, baseRepo func() (ghrepo.Interface, error)) (int, func() (ghrepo.Interface, error), error) {
	if u, err := url.Parse(arg); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		m := pullURLPath.FindStringSubmatch(u.Path)
		if m == nil || u.Hostname() == "" {
			return 0, nil, fmt.Errorf("invalid pull request URL: %q", arg)
		}
		number, err := strconv.Atoi(m[3])
		if err != nil || number < 1 {
			return 0, nil, fmt.Errorf("invalid pull request URL: %q", arg)
		}
		repo := ghrepo.NewWithHost(m[1], m[2], u.Hostname())
		return number, func() (ghrepo.Interface, error) { return repo, nil }, nil
	}

	number, err := strconv.Atoi(arg)
	if err != nil || number < 1 {
		return 0, nil, fmt.Errorf("invalid pull request number or URL: %q", arg)
	}
	return number, baseRepo, nil
}

// ParseArtifactNumber reads an <artifact-number> argument, which must be a
// whole number of at least 1, so a mistyped number fails before any request.
func ParseArtifactNumber(arg string) (int, error) {
	number, err := strconv.Atoi(arg)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("invalid artifact number: %q", arg)
	}
	return number, nil
}

// MissingArtifactMessage is the usage error for a command that needs an
// artifact when none is named: no arguments, or a lone argument that isn't an
// artifact URL, such as a pull request alone.
const MissingArtifactMessage = "artifact number or URL is required"

// Identifier selects an artifact by number, which selects any artifact on
// the pull request, or by name, which selects the authenticated user's own
// artifact.
type Identifier struct {
	Number int
	Name   string
}

// String returns the identifier as the API's path segment.
func (i Identifier) String() string {
	if i.Name != "" {
		return i.Name
	}
	return strconv.Itoa(i.Number)
}

// Label returns the identifier for messages: a number, or a quoted name.
func (i Identifier) Label() string {
	if i.Name != "" {
		return strconv.Quote(i.Name)
	}
	return strconv.Itoa(i.Number)
}

// digits matches an argument that is an artifact number rather than a name.
var digits = regexp.MustCompile(`^[0-9]+$`)

// ParseArtifactArgs reads the arguments of a command that names artifacts in
// either of two forms, {<pull-request> <artifact-number-or-name>... |
// <artifact-url>...}, and returns the pull request number, the function that
// resolves its repository, and the artifacts in argument order. args must not
// be empty, which the command's Args check ensures.
//
// The first argument decides the form. When it's an artifact URL, every
// argument must be one, all on the same pull request, since the command's
// results name one pull request. An artifact URL names its own repository,
// like a pull request URL in ParsePullArg, and any URL that goes on past its
// pull request number is read as one. Otherwise, the first argument is the
// pull request, read by ParsePullArg, and the rest are artifacts: a value made
// up only of ASCII digits is a number, and any other value is a name. Either
// way, a repeated artifact is an error, since a second request for it could
// only fail or repeat the first.
//
// With allowNames false, every artifact must be a number.
func ParseArtifactArgs(args []string, baseRepo func() (ghrepo.Interface, error), allowNames bool) (int, func() (ghrepo.Interface, error), []Identifier, error) {
	if isArtifactURL(args[0]) {
		return parseArtifactURLs(args)
	}
	if len(args) == 1 {
		return 0, nil, nil, errors.New(MissingArtifactMessage)
	}

	pullNumber, repo, err := ParsePullArg(args[0], baseRepo)
	if err != nil {
		return 0, nil, nil, err
	}
	ids := make([]Identifier, 0, len(args)-1)
	for _, arg := range args[1:] {
		id, err := parseIdentifier(arg, allowNames)
		if err != nil {
			return 0, nil, nil, err
		}
		if ids, err = appendNew(ids, id); err != nil {
			return 0, nil, nil, err
		}
	}
	return pullNumber, repo, ids, nil
}

// ParseArtifactArg is ParseArtifactArgs for a command that takes one
// artifact, {<pull-request> <artifact-number-or-name> | <artifact-url>}. A
// second artifact URL is always one too many, so it's refused before the
// URLs' pull requests and numbers are compared.
func ParseArtifactArg(args []string, baseRepo func() (ghrepo.Interface, error), allowNames bool) (int, func() (ghrepo.Interface, error), Identifier, error) {
	if len(args) > 1 && isArtifactURL(args[0]) {
		return 0, nil, Identifier{}, errors.New("too many arguments")
	}
	pullNumber, repo, ids, err := ParseArtifactArgs(args, baseRepo, allowNames)
	if err != nil {
		return 0, nil, Identifier{}, err
	}
	if len(ids) != 1 {
		return 0, nil, Identifier{}, errors.New("too many arguments")
	}
	return pullNumber, repo, ids[0], nil
}

func parseIdentifier(arg string, allowNames bool) (Identifier, error) {
	if digits.MatchString(arg) || !allowNames {
		number, err := ParseArtifactNumber(arg)
		if err != nil {
			return Identifier{}, err
		}
		return Identifier{Number: number}, nil
	}
	if strings.TrimSpace(arg) == "" {
		return Identifier{}, errors.New("artifact name cannot be blank")
	}
	// A URL after the pull request is a misplaced artifact URL, not a name.
	if u, err := url.Parse(arg); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return Identifier{}, fmt.Errorf("invalid artifact number or name: %q", arg)
	}
	return Identifier{Name: arg}, nil
}

// artifactURLPath matches the path of an artifact's page on GitHub:
// /<owner>/<repo>/pull/<pull-request>/artifacts/<number>.
var artifactURLPath = regexp.MustCompile(`^/([^/]+)/([^/]+)/pull/(\d+)/artifacts/(\d+)/?$`)

// pastPullPath matches a path that goes on past its pull request or issue
// number. Such a URL can only be meant as an artifact URL, so a mistyped one
// fails instead of naming its whole pull request.
var pastPullPath = regexp.MustCompile(`^/[^/]+/[^/]+/(?:pull|issues)/[^/]+/.`)

// isArtifactURL reports whether arg is meant as an artifact URL: an http(s)
// URL whose path goes on past its pull request number. parseArtifactURL
// decides whether it's a valid one.
func isArtifactURL(arg string) bool {
	u, err := url.Parse(arg)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && pastPullPath.MatchString(u.Path)
}

// parseArtifactURLs reads every argument as an artifact URL on the same pull
// request.
func parseArtifactURLs(args []string) (int, func() (ghrepo.Interface, error), []Identifier, error) {
	var repo ghrepo.Interface
	var pullNumber int
	ids := make([]Identifier, 0, len(args))
	for _, arg := range args {
		r, pull, number, err := parseArtifactURL(arg)
		if err != nil {
			return 0, nil, nil, err
		}
		if repo == nil {
			repo, pullNumber = r, pull
		} else if pull != pullNumber || !ghrepo.IsSame(r, repo) {
			return 0, nil, nil, errors.New("artifact URLs must all be on the same pull request")
		}
		if ids, err = appendNew(ids, Identifier{Number: number}); err != nil {
			return 0, nil, nil, err
		}
	}
	return pullNumber, func() (ghrepo.Interface, error) { return repo, nil }, ids, nil
}

// parseArtifactURL reads an artifact URL into its repository, pull request
// number and artifact number. Its query and fragment are ignored: only those
// three are read from it, and requests go to the API.
func parseArtifactURL(arg string) (ghrepo.Interface, int, int, error) {
	invalid := fmt.Errorf("invalid artifact URL: %q", arg)
	u, err := url.Parse(arg)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, 0, 0, invalid
	}
	m := artifactURLPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, 0, 0, invalid
	}
	pullNumber, err := strconv.Atoi(m[3])
	if err != nil || pullNumber < 1 {
		return nil, 0, 0, invalid
	}
	number, err := strconv.Atoi(m[4])
	if err != nil || number < 1 {
		return nil, 0, 0, invalid
	}
	return ghrepo.NewWithHost(m[1], m[2], u.Hostname()), pullNumber, number, nil
}

// appendNew appends id to ids, refusing an artifact already there.
func appendNew(ids []Identifier, id Identifier) ([]Identifier, error) {
	if slices.Contains(ids, id) {
		if id.Name != "" {
			return nil, fmt.Errorf("duplicate artifact name: %q", id.Name)
		}
		return nil, fmt.Errorf("duplicate artifact number: %d", id.Number)
	}
	return append(ids, id), nil
}

// FindVersion returns the version numbered number from an artifact's edit
// history, or nil for the current version. Versions come newest first, so the
// newest version's number means the current version, like 0 does. A number
// the API didn't return is an error.
func FindVersion(a *client.ArtifactWithVersions, number int) (*client.Version, error) {
	if number == 0 {
		return nil, nil
	}
	i := slices.IndexFunc(a.Versions, func(v client.Version) bool { return v.Version == number })
	switch {
	case i < 0:
		return nil, fmt.Errorf("version %d not found for artifact %d", number, a.Number)
	case i == 0:
		return nil, nil
	}
	return &a.Versions[i], nil
}

// CheckType refuses an artifact whose type this version of the extension
// doesn't know. A new type can need handling it doesn't have, so commands
// whose behavior depends on the type refuse it instead of guessing. Commands
// that work the same for every type, such as list, don't call it.
func CheckType(a client.Artifact) error {
	if slices.Contains(client.Types, a.Type) {
		return nil
	}
	return fmt.Errorf("artifact %d has type %q, which this version of gh pr-artifact doesn't support; upgrade it", a.Number, a.Type)
}

// SupportsAttachments reports whether an artifact of type artifactType can
// take --attach files. Attachments go in Markdown, which only generic
// artifacts hold.
func SupportsAttachments(artifactType string) bool {
	return artifactType == client.TypeGeneric
}

// fullOID matches a full commit OID: 40 or 64 lowercase hex characters.
var fullOID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// ValidateCommit checks a --commit value before any request. An empty value
// is allowed, and with allowSelectors, so are current and all.
func ValidateCommit(value string, allowSelectors bool) error {
	if value == "" || fullOID.MatchString(value) || (allowSelectors && (value == "all" || value == "current")) {
		return nil
	}
	if allowSelectors {
		return cmdutil.FlagErrorf("`--commit` must be a full 40 or 64 character lowercase hex OID, current, or all")
	}
	return cmdutil.FlagErrorf("`--commit` must be a full 40 or 64 character lowercase hex OID")
}

// NewUploader returns the uploader for a command's --attach files, which
// upload against the pull request's repository with the token for its host.
// On github.com, in GitHub Actions or with a codespace's GITHUB_TOKEN, each
// upload first reserves an upload grant for the pull request, which is how
// those tokens can upload.
func NewUploader(httpClient func() (*http.Client, error), repo ghrepo.Interface, pull *client.PullRequest) (*attachments.Uploader, error) {
	hc, err := httpClient()
	if err != nil {
		return nil, err
	}
	var reservation *attachments.Reservation
	if strings.EqualFold(repo.RepoHost(), "github.com") && (os.Getenv("GITHUB_ACTIONS") == "true" || usesCodespaceToken()) {
		reservation = &attachments.Reservation{PullRequest: pull.Number}
	}
	return attachments.NewUploader(hc, repo.RepoHost(), pull.RepositoryID, reservation)
}

// usesCodespaceToken reports whether github.com requests use the GITHUB_TOKEN
// a codespace sets, including through GH_TOKEN. A different GH_TOKEN, such as a
// personal access token set as a codespace secret, takes precedence and
// uploads without a grant.
func usesCodespaceToken() bool {
	if os.Getenv("CODESPACES") != "true" {
		return false
	}
	codespaceToken := os.Getenv("GITHUB_TOKEN")
	token, _ := ghauth.TokenFromEnvOrConfig("github.com")
	return codespaceToken != "" && token == codespaceToken
}

// ShortOID abbreviates a commit OID to seven characters for the terminal.
func ShortOID(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}
