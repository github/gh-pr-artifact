package output

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/tableprinter"
	"github.com/cli/go-gh/v2/pkg/text"
	"github.com/github/gh-pr-artifact/internal/api"
)

// Result identifies one saved artifact in stable command output.
type Result struct {
	Number int
	Name   string
	Source string
}

// Printer renders concise terminal output or stable tab-separated output.
type Printer struct {
	Out           io.Writer
	ErrOut        io.Writer
	IsStdoutTTY   func() bool
	TerminalWidth func() (int, error)
}

// Success reports an artifact the command acted on. message is the terminal
// text, such as "Updated artifact 7 (report) on OWNER/REPO#12".
func (p Printer) Success(status string, result Result, message string) {
	if !p.isTTY() {
		p.printLine(status, result, "")
		return
	}
	fmt.Fprintf(p.Out, "✓ %s\n", message)
}

// Partial reports an artifact the command saved while other work failed.
func (p Printer) Partial(status string, result Result, message string, err error) {
	if !p.isTTY() {
		p.printLine(status, result, clean(err.Error()))
		return
	}
	fmt.Fprintf(p.ErrOut, "! %s, but %s\n", message, clean(err.Error()))
}

// Unchanged reports an artifact left alone because it already was as asked.
func (p Printer) Unchanged(result Result, message, reason string) {
	if !p.isTTY() {
		p.printLine("skipped", result, reason)
		return
	}
	fmt.Fprintf(p.ErrOut, "! %s\n", message)
}

// Message is the terminal text for a saved artifact, such as
// "Created artifact 7 (report) on OWNER/REPO#12".
func Message(status string, result Result, repo string, pullNumber int) string {
	return fmt.Sprintf("%s artifact %d (%s) on %s#%d", strings.ToUpper(status[:1])+status[1:], result.Number, clean(result.Name), repo, pullNumber)
}

func (p Printer) Failure(result Result, action string, err error) {
	if !p.isTTY() {
		p.printLine("failed", result, clean(err.Error()))
		return
	}
	fmt.Fprintf(p.ErrOut, "X Failed to %s: %s\n", action, clean(err.Error()))
}

// List prints artifact identities, types, and associated commits without
// their bodies. filtered reports whether the artifacts were filtered by type.
func (p Printer) List(artifacts []api.Artifact, repo string, pullNumber int, filtered bool) error {
	tty := p.isTTY()
	ref := fmt.Sprintf("%s#%d", repo, pullNumber)
	width := 80
	if tty {
		if len(artifacts) == 0 {
			message := "no artifacts found on " + ref
			if filtered {
				message = "no artifacts match your search on " + ref
			}
			_, err := fmt.Fprintln(p.ErrOut, message)
			return err
		}
		var err error
		width, err = p.width()
		if err != nil {
			return err
		}
		header := fmt.Sprintf("Showing %s on %s", text.Pluralize(len(artifacts), "artifact"), ref)
		if filtered && len(artifacts) == 1 {
			header += " that matches your search"
		} else if filtered {
			header += " that match your search"
		}
		if _, err := fmt.Fprintf(p.Out, "\n%s\n\n", header); err != nil {
			return err
		}
	}
	table := tableprinter.New(p.Out, tty, width)
	table.AddHeader([]string{"NUMBER", "NAME", "TYPE", "COMMIT", "UPDATED"})
	now := time.Now()
	for _, artifact := range artifacts {
		commit := artifact.CommitOID
		if tty && len(commit) > 7 {
			commit = commit[:7]
		}
		table.AddField(strconv.Itoa(artifact.Number))
		table.AddField(clean(artifact.Name))
		table.AddField(clean(artifact.Type))
		table.AddField(clean(commit))
		updated := ""
		if artifact.UpdatedAt != nil {
			if tty {
				updated = text.RelativeTimeAgo(now, *artifact.UpdatedAt)
			} else {
				updated = artifact.UpdatedAt.Format(time.RFC3339)
			}
		}
		table.AddField(updated)
		table.EndRow()
	}
	return table.Render()
}

func (p Printer) printLine(status string, result Result, reason string) {
	number := ""
	if result.Number > 0 {
		number = fmt.Sprintf("%d", result.Number)
	}
	fmt.Fprintf(p.Out, "%s\t%s\t%s\t%s\t%s\n", status, number, clean(result.Name), clean(result.Source), reason)
}

func (p Printer) isTTY() bool {
	return p.IsStdoutTTY != nil && p.IsStdoutTTY()
}

func (p Printer) width() (int, error) {
	if p.isTTY() && p.TerminalWidth != nil {
		width, err := p.TerminalWidth()
		if err != nil {
			return 0, fmt.Errorf("failed to determine terminal width: %w", err)
		}
		if width > 0 {
			return width, nil
		}
	}
	return 80, nil
}

func clean(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
