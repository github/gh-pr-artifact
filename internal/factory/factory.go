// Package factory stands in for the parts of github.com/cli/cli/v2's
// cmdutil.Factory that the artifact commands use. gh's own factory needs gh's
// internal config, which an extension can't import, so this one builds the
// same dependencies from go-gh and gh's public packages.
package factory

import (
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/iostreams"
	ghauth "github.com/cli/go-gh/v2/pkg/auth"
	"github.com/cli/go-gh/v2/pkg/browser"
	"github.com/cli/go-gh/v2/pkg/config"
	"github.com/cli/go-gh/v2/pkg/prompter"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/ghrepo"
	"github.com/spf13/cobra"
)

// Browser opens a URL, like gh's browser.Browser.
type Browser interface {
	Browse(string) error
}

// Prompter is the part of gh's prompter.Prompter the commands use.
type Prompter interface {
	Confirm(string, bool) (bool, error)
}

// Factory holds the dependencies commands share, with the field names of
// cmdutil.Factory.
type Factory struct {
	AppVersion string

	IOStreams  *iostreams.IOStreams
	HttpClient func() (*http.Client, error)
	BaseRepo   func() (ghrepo.Interface, error)
	Browser    Browser
	Prompter   Prompter
}

// New returns the factory for a gh extension run.
func New(appVersion string) *Factory {
	cfg, _ := config.Read(nil)
	ios := newIOStreams(cfg)
	f := &Factory{
		AppVersion: appVersion,
		IOStreams:  ios,
		Browser:    browser.New("", ios.Out, ios.ErrOut),
		Prompter:   prompter.New(ios.In, ios.Out, ios.ErrOut),
	}
	f.HttpClient = func() (*http.Client, error) {
		return api.NewHTTPClient(api.HTTPClientOptions{
			AppVersion:  appVersion,
			Config:      tokenSource{},
			Log:         ios.ErrOut,
			LogColorize: ios.ColorEnabled(),
		})
	}
	f.BaseRepo = func() (ghrepo.Interface, error) {
		repo, err := repository.Current()
		if err != nil {
			return nil, err
		}
		return ghrepo.NewWithHost(repo.Owner, repo.Name, repo.Host), nil
	}
	return f
}

// newIOStreams applies the environment and config that gh applies to its own
// IOStreams for prompting and paging.
func newIOStreams(cfg *config.Config) *iostreams.IOStreams {
	ios := iostreams.System()
	if _, ok := os.LookupEnv("GH_PROMPT_DISABLED"); ok {
		ios.SetNeverPrompt(true)
	} else if value, _ := configValue(cfg, "prompt"); value == "disabled" {
		ios.SetNeverPrompt(true)
	}
	if pager, ok := os.LookupEnv("GH_PAGER"); ok {
		ios.SetPager(pager)
	} else if value, _ := configValue(cfg, "pager"); value != "" {
		ios.SetPager(value)
	}
	return ios
}

func configValue(cfg *config.Config, key string) (string, error) {
	if cfg == nil {
		return "", nil
	}
	return cfg.Get([]string{key})
}

// tokenSource gives api.NewHTTPClient the token gh uses for each host.
type tokenSource struct{}

func (tokenSource) ActiveToken(host string) (string, string) {
	return ghauth.TokenForHost(host)
}

func (tokenSource) HostForAPIHost(string) (string, bool) {
	return "", false
}

// EnableRepoOverride adds the persistent -R flag, like cmdutil.EnableRepoOverride:
// -R, then GH_REPO, replace the base repository.
func EnableRepoOverride(cmd *cobra.Command, f *Factory) {
	cmd.PersistentFlags().StringP("repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	_ = cmd.RegisterFlagCompletionFunc("repo", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		repo, err := repository.Current()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		results := []string{repo.Owner + "/" + repo.Name}
		if host, _ := ghauth.DefaultHost(); !strings.EqualFold(repo.Host, host) {
			results[0] = repo.Host + "/" + results[0]
		}
		if !strings.HasPrefix(results[0], toComplete) {
			results = nil
		}
		sort.Strings(results)
		return results, cobra.ShellCompDirectiveNoFileComp
	})

	cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		repoOverride, _ := cmd.Flags().GetString("repo")
		f.BaseRepo = OverrideBaseRepoFunc(f.BaseRepo, repoOverride)
		return nil
	}
}

// OverrideBaseRepoFunc is cmdutil.OverrideBaseRepoFunc.
func OverrideBaseRepoFunc(baseRepoFunc func() (ghrepo.Interface, error), override string) func() (ghrepo.Interface, error) {
	if override == "" {
		override = os.Getenv("GH_REPO")
	}
	if override != "" {
		return func() (ghrepo.Interface, error) {
			return ghrepo.FromFullName(override)
		}
	}
	return baseRepoFunc
}
