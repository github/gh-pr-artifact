package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/github/gh-pr-artifact/internal/api"
)

func TestViewRendersMarkdownAndNeutralizesTerminalControlSequences(t *testing.T) {
	var out bytes.Buffer
	p := Printer{Out: &out, IsStdoutTTY: func() bool { return true }}
	artifact := api.Artifact{Number: 7, Name: "report", Body: "# Results\n\nPassed.\x1b]0;injected-title\x07"}
	if err := p.View(artifact, "octo/project", 12); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "report octo/project#12\nArtifact 7\n") || !strings.Contains(got, "Passed.") || strings.Contains(got, "\x1b]0;injected-title") {
		t.Fatalf("unexpected rendered output: %q", got)
	}
}
