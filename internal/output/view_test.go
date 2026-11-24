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
	artifact := api.Artifact{Number: 7, Type: api.ArtifactTypeGeneric, Name: "report", Body: "# Results\n\nPassed.\x1b]0;injected-title\x07"}
	if err := p.View(artifact, "octo/project", 12); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "report octo/project#12\nArtifact 7 | type generic\n") || !strings.Contains(got, "Passed.") || strings.Contains(got, "\x1b]0;injected-title") {
		t.Fatalf("unexpected rendered output: %q", got)
	}
}

func TestViewShowsEmbeddedHTMLSourceAndNeutralizesTerminalControlSequences(t *testing.T) {
	var out bytes.Buffer
	p := Printer{Out: &out, IsStdoutTTY: func() bool { return true }}
	artifact := api.Artifact{Number: 7, Type: api.ArtifactTypeEmbeddedHTML, Name: "report", Body: "<h1>Results</h1>\x1b]0;injected-title\x07"}
	if err := p.View(artifact, "octo/project", 12); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "Artifact 7 | type embedded_html") || !strings.Contains(got, "<h1>Results</h1>") || strings.Contains(got, "\x1b]0;injected-title") {
		t.Fatalf("unexpected rendered output: %q", got)
	}
}

func TestJSONIncludesArtifactType(t *testing.T) {
	var out bytes.Buffer
	options := JSONOptions{Fields: []string{"type"}}
	if err := options.Validate(true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := options.Write(Printer{Out: &out}, []api.Artifact{{Type: api.ArtifactTypeEmbeddedHTML}}, true); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "{\"type\":\"embedded_html\"}\n"; got != want {
		t.Fatalf("output=%q, want %q", got, want)
	}
}
