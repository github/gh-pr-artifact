package output

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/asciisanitizer"
	"github.com/cli/go-gh/v2/pkg/markdown"
	"github.com/cli/go-gh/v2/pkg/tableprinter"
	"github.com/cli/go-gh/v2/pkg/term"
	"github.com/cli/go-gh/v2/pkg/text"
	"github.com/github/gh-pr-artifact/internal/api"
	"golang.org/x/text/transform"
)

// View prints an artifact, or an earlier version of it when viewing is set,
// with its edit history. When piped, it prints fixed key lines, "--", and the
// raw body.
func (p Printer) View(artifact api.ArtifactWithVersions, viewing *api.Version, repo string, pullNumber int) error {
	name, body, commit := artifact.Name, artifact.Body, artifact.CommitOID
	updatedBy, updatedAt := artifact.UpdatedByActor, artifact.UpdatedAt
	version := ""
	if len(artifact.Versions) > 0 {
		version = strconv.Itoa(artifact.Versions[0].Version)
	}
	if viewing != nil {
		name, body, commit = viewing.Name, viewing.Body, viewing.CommitOID
		updatedBy, updatedAt = viewing.Actor, viewing.CreatedAt
		version = strconv.Itoa(viewing.Version)
	}

	if !p.isTTY() {
		_, err := fmt.Fprintf(p.Out, "name:\t%s\nnumber:\t%d\nversion:\t%s\ntype:\t%s\ncommit:\t%s\ncreator:\t%s\ncreated:\t%s\nupdated-by:\t%s\nupdated:\t%s\nurl:\t%s\n--\n%s\n",
			clean(name), artifact.Number, version, clean(artifact.Type), clean(commit), login(artifact.Creator), timestamp(artifact.CreatedAt),
			login(updatedBy), timestamp(updatedAt), artifact.URL, body)
		return err
	}

	width, err := p.width()
	if err != nil {
		return err
	}
	sanitized, _, err := transform.String(&asciisanitizer.Sanitizer{}, body)
	if err != nil {
		return err
	}
	rendered := sanitized
	if artifact.Type != api.ArtifactTypeEmbeddedHTML {
		rendered, err = markdown.Render(sanitized, markdown.WithTheme(term.FromEnv().Theme()), markdown.WithWrap(width))
		if err != nil {
			return err
		}
	}
	rendered = strings.TrimRight(rendered, "\n")

	now := time.Now()
	if _, err := fmt.Fprintf(p.Out, "%s %s#%d\n%s\n\n%s\n\n", clean(name), repo, pullNumber, metadataLine(artifact.Artifact, viewing, commit, now), rendered); err != nil {
		return err
	}
	if len(artifact.Versions) > 0 {
		fmt.Fprintln(p.Out, "Edit history")
		table := tableprinter.New(p.Out, true, width)
		for i, v := range artifact.Versions {
			table.AddField(strconv.Itoa(v.Version))
			table.AddField(displayName(v.Actor))
			if v.CreatedAt != nil {
				table.AddField(text.RelativeTimeAgo(now, *v.CreatedAt))
			} else {
				table.AddField("")
			}
			table.AddField(shortOID(v.CommitOID))
			switch {
			case i == 0:
				table.AddField("Current")
			case viewing != nil && v.Version == viewing.Version:
				table.AddField("Viewing")
			default:
				table.AddField("")
			}
			table.EndRow()
		}
		if err := table.Render(); err != nil {
			return err
		}
		fmt.Fprintln(p.Out)
	}
	_, err = fmt.Fprintf(p.Out, "View this artifact on GitHub: %s\n", artifact.URL)
	return err
}

// metadataLine describes the artifact, or the earlier version being viewed.
func metadataLine(artifact api.Artifact, viewing *api.Version, commit string, now time.Time) string {
	parts := []string{fmt.Sprintf("Artifact %d", artifact.Number), clean(artifact.Type)}
	if viewing != nil {
		parts = append(parts, fmt.Sprintf("Version %d", viewing.Version))
	}
	if commit != "" {
		parts = append(parts, "commit "+shortOID(commit))
	}
	if viewing != nil {
		if viewing.CreatedAt != nil {
			action := "updated"
			if viewing.Version == 1 {
				action = "created"
			}
			parts = append(parts, fmt.Sprintf("%s %s %s", displayName(viewing.Actor), action, text.RelativeTimeAgo(now, *viewing.CreatedAt)))
		}
		return strings.Join(parts, " • ")
	}
	if artifact.CreatedAt != nil {
		parts = append(parts, fmt.Sprintf("%s created %s", displayName(artifact.Creator), text.RelativeTimeAgo(now, *artifact.CreatedAt)))
	}
	if artifact.UpdatedAt != nil && (artifact.CreatedAt == nil || !artifact.UpdatedAt.Equal(*artifact.CreatedAt)) {
		parts = append(parts, fmt.Sprintf("%s updated %s", displayName(artifact.UpdatedByActor), text.RelativeTimeAgo(now, *artifact.UpdatedAt)))
	}
	return strings.Join(parts, " • ")
}

func shortOID(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

// displayName shows a null actor as ghost, like a deleted user.
func displayName(actor *api.Actor) string {
	if actor == nil {
		return "ghost"
	}
	return clean(actor.Login)
}

func login(actor *api.Actor) string {
	if actor == nil {
		return ""
	}
	return clean(actor.Login)
}

func timestamp(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format(time.RFC3339)
}
