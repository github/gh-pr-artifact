package target

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"

	"github.com/cli/go-gh/v2/pkg/repository"
)

var pullPath = regexp.MustCompile(`^/([^/]+)/([^/]+)/pull/([1-9][0-9]*)/?$`)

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
