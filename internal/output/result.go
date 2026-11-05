package output

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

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
	Out         io.Writer
	ErrOut      io.Writer
	IsStdoutTTY func() bool
}

func (p Printer) Success(result Result, repo string, pullNumber int) {
	if !p.isTTY() {
		p.printLine("saved", result, "")
		return
	}
	fmt.Fprintf(p.Out, "✓ Saved artifact %d (%s) on %s#%d\n", result.Number, clean(result.Name), repo, pullNumber)
}

func (p Printer) Partial(result Result, repo string, pullNumber int, err error) {
	if !p.isTTY() {
		p.printLine("saved", result, clean(err.Error()))
		return
	}
	fmt.Fprintf(p.ErrOut, "! Saved artifact %d (%s) on %s#%d, but %s\n", result.Number, clean(result.Name), repo, pullNumber, clean(err.Error()))
}

func (p Printer) Failure(result Result, action string, err error) {
	if !p.isTTY() {
		p.printLine("failed", result, clean(err.Error()))
		return
	}
	fmt.Fprintf(p.ErrOut, "X Failed to %s: %s\n", action, clean(err.Error()))
}

// List prints artifact identities and associated commits without their bodies.
func (p Printer) List(artifacts []api.Artifact) error {
	out := p.Out
	tty := p.isTTY()
	var table *tabwriter.Writer
	if tty {
		if len(artifacts) == 0 {
			_, err := fmt.Fprintln(out, "No artifacts found")
			return err
		}
		table = tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		out = table
		if _, err := fmt.Fprintln(out, "NUMBER\tNAME\tCOMMIT"); err != nil {
			return err
		}
	}
	for _, artifact := range artifacts {
		commit := artifact.CommitOID
		if tty && len(commit) > 7 {
			commit = commit[:7]
		}
		if _, err := fmt.Fprintf(out, "%d\t%s\t%s\n", artifact.Number, clean(artifact.Name), clean(commit)); err != nil {
			return err
		}
	}
	if tty {
		return table.Flush()
	}
	return nil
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

func clean(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
