package target

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"

	"github.com/cli/go-gh/v2/pkg/repository"
)

var (
	pullPath     = regexp.MustCompile(`^/([^/]+)/([^/]+)/pull/([1-9][0-9]*)/?$`)
	artifactPath = regexp.MustCompile(`^/([^/]+)/([^/]+)/pull/([1-9][0-9]*)/artifacts/([1-9][0-9]*)/?$`)
	pastPullPath = regexp.MustCompile(`^/[^/]+/[^/]+/(?:pull|issues)/[^/]+/.`)
	digits       = regexp.MustCompile(`^[0-9]+$`)
)

// MissingArtifactMessage is the error for a command that names no artifact.
const MissingArtifactMessage = "artifact number or URL is required"

// Pull identifies the target repository and pull request.
type Pull struct {
	Repository repository.Repository
	Number     int
}

// Resolve parses a pull request number or URL. A URL selects its own
// repository; otherwise repoFlag or the normal gh repository selection is used.
func Resolve(arg, repoFlag string, current func() (repository.Repository, error)) (Pull, error) {
	if parsed, ok, err := parseURL(arg); ok || err != nil {
		return parsed, err
	}

	number, err := strconv.Atoi(arg)
	if err != nil || number < 1 {
		return Pull{}, fmt.Errorf("invalid pull request number or URL: %q", arg)
	}

	var repo repository.Repository
	if repoFlag != "" {
		repo, err = repository.Parse(repoFlag)
	} else {
		repo, err = current()
	}
	if err != nil {
		return Pull{}, err
	}
	if repo.Host == "" || repo.Owner == "" || repo.Name == "" {
		return Pull{}, fmt.Errorf("could not determine the target repository")
	}
	return Pull{Repository: repo, Number: number}, nil
}

func parseURL(value string) (Pull, bool, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return Pull{}, false, nil
	}
	if u.User != nil || u.Port() != "" {
		return Pull{}, true, fmt.Errorf("invalid pull request URL: %q", value)
	}
	match := pullPath.FindStringSubmatch(u.Path)
	if match == nil {
		return Pull{}, true, fmt.Errorf("invalid pull request URL: %q", value)
	}
	number, err := strconv.Atoi(match[3])
	if err != nil {
		return Pull{}, true, fmt.Errorf("invalid pull request URL: %q", value)
	}
	return Pull{
		Repository: repository.Repository{Host: u.Hostname(), Owner: match[1], Name: match[2]},
		Number:     number,
	}, true, nil
}

// Identifier selects an artifact by number, which selects any artifact, or by
// name, which selects the authenticated user's own artifact.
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

// ResolveArtifacts reads {<pull-request> <artifact-number-or-name>... | <artifact-url>...}.
// The first argument decides the form. Artifact URLs select their own
// repository and must all be on one pull request. A value made up only of
// ASCII digits is a number; any other value is a name. Repeats are refused.
func ResolveArtifacts(args []string, repoFlag string, current func() (repository.Repository, error)) (Pull, []Identifier, error) {
	if len(args) == 0 {
		return Pull{}, nil, errors.New(MissingArtifactMessage)
	}
	if isArtifactURL(args[0]) {
		var pull Pull
		ids := make([]Identifier, 0, len(args))
		for i, arg := range args {
			p, number, err := parseArtifactURL(arg)
			if err != nil {
				return Pull{}, nil, err
			}
			if i == 0 {
				pull = p
			} else if p != pull {
				return Pull{}, nil, errors.New("artifact URLs must all be on the same pull request")
			}
			if ids, err = appendNew(ids, Identifier{Number: number}); err != nil {
				return Pull{}, nil, err
			}
		}
		return pull, ids, nil
	}
	if len(args) == 1 {
		return Pull{}, nil, errors.New(MissingArtifactMessage)
	}
	ids := make([]Identifier, 0, len(args)-1)
	for _, arg := range args[1:] {
		id := Identifier{Name: arg}
		if digits.MatchString(arg) {
			number, err := ParseArtifactNumber(arg)
			if err != nil {
				return Pull{}, nil, err
			}
			id = Identifier{Number: number}
		}
		var err error
		if ids, err = appendNew(ids, id); err != nil {
			return Pull{}, nil, err
		}
	}
	pull, err := Resolve(args[0], repoFlag, current)
	if err != nil {
		return Pull{}, nil, err
	}
	return pull, ids, nil
}

// ResolveArtifact reads {<pull-request> <artifact-number-or-name> | <artifact-url>}.
func ResolveArtifact(args []string, repoFlag string, current func() (repository.Repository, error)) (Pull, Identifier, error) {
	if len(args) > 1 && isArtifactURL(args[0]) {
		return Pull{}, Identifier{}, errors.New("too many arguments")
	}
	pull, ids, err := ResolveArtifacts(args, repoFlag, current)
	if err != nil {
		return Pull{}, Identifier{}, err
	}
	if len(ids) != 1 {
		return Pull{}, Identifier{}, errors.New("too many arguments")
	}
	return pull, ids[0], nil
}

// ParseArtifactNumber reads a positive artifact number.
func ParseArtifactNumber(value string) (int, error) {
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("invalid artifact number: %q", value)
	}
	return number, nil
}

func isArtifactURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && pastPullPath.MatchString(u.Path)
}

func parseArtifactURL(value string) (Pull, int, error) {
	invalid := fmt.Errorf("invalid artifact URL: %q", value)
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Port() != "" {
		return Pull{}, 0, invalid
	}
	match := artifactPath.FindStringSubmatch(u.Path)
	if match == nil {
		return Pull{}, 0, invalid
	}
	pullNumber, err := strconv.Atoi(match[3])
	if err != nil {
		return Pull{}, 0, invalid
	}
	number, err := strconv.Atoi(match[4])
	if err != nil {
		return Pull{}, 0, invalid
	}
	return Pull{
		Repository: repository.Repository{Host: u.Hostname(), Owner: match[1], Name: match[2]},
		Number:     pullNumber,
	}, number, nil
}

func appendNew(ids []Identifier, id Identifier) ([]Identifier, error) {
	if slices.Contains(ids, id) {
		if id.Name != "" {
			return nil, fmt.Errorf("duplicate artifact name: %q", id.Name)
		}
		return nil, fmt.Errorf("duplicate artifact number: %d", id.Number)
	}
	return append(ids, id), nil
}
