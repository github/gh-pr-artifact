package output

import (
	"fmt"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/asciisanitizer"
	"github.com/cli/go-gh/v2/pkg/markdown"
	"github.com/cli/go-gh/v2/pkg/term"
	"github.com/cli/go-gh/v2/pkg/text"
	"github.com/github/gh-pr-artifact/internal/api"
	"golang.org/x/text/transform"
)

// View prints metadata and Markdown, using a fixed raw layout when piped.
func (p Printer) View(artifact api.Artifact, repo string, pullNumber int) error {
	creator := ""
	if artifact.Creator != nil {
		creator = clean(artifact.Creator.Login)
	}
	if !p.isTTY() {
		_, err := fmt.Fprintf(p.Out, "name:\t%s\nnumber:\t%d\ntype:\t%s\ncommit:\t%s\ncreator:\t%s\ncreated:\t%s\nupdated:\t%s\n--\n%s\n",
			clean(artifact.Name), artifact.Number, clean(artifact.Type), clean(artifact.CommitOID), creator, timestamp(artifact.CreatedAt), timestamp(artifact.UpdatedAt), artifact.Body)
		return err
	}
	width, err := p.width()
	if err != nil {
		return err
	}
	rendered := artifact.Body
	body, _, err := transform.String(&asciisanitizer.Sanitizer{}, artifact.Body)
	if err != nil {
		return err
	}
	if artifact.Type == api.ArtifactTypeEmbeddedHTML {
		rendered = body
	} else {
		rendered, err = markdown.Render(body, markdown.WithTheme(term.FromEnv().Theme()), markdown.WithWrap(width))
		if err != nil {
			return err
		}
	}
	metadata := []string{fmt.Sprintf("Artifact %d", artifact.Number), "type " + clean(artifact.Type)}
	if artifact.CommitOID != "" {
		metadata = append(metadata, "commit "+artifact.CommitOID)
	}
	if creator != "" {
		metadata = append(metadata, "by "+creator)
	}
	now := time.Now()
	if artifact.CreatedAt != nil {
		metadata = append(metadata, "created "+text.RelativeTimeAgo(now, *artifact.CreatedAt))
	}
	if artifact.UpdatedAt != nil && (artifact.CreatedAt == nil || !artifact.UpdatedAt.Equal(*artifact.CreatedAt)) {
		metadata = append(metadata, "updated "+text.RelativeTimeAgo(now, *artifact.UpdatedAt))
	}
	_, err = fmt.Fprintf(p.Out, "%s %s#%d\n%s\n\n%s\n", clean(artifact.Name), repo, pullNumber, strings.Join(metadata, " | "), rendered)
	return err
}

func timestamp(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format(time.RFC3339)
}
