package output

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/github/gh-pr-artifact/internal/api"
)

func TestViewRendersMarkdownAndNeutralizesTerminalControlSequences(t *testing.T) {
	var out bytes.Buffer
	p := Printer{Out: &out, IsStdoutTTY: func() bool { return true }}
	created := time.Now().Add(-3 * time.Hour)
	updated := time.Now().Add(-90 * time.Minute)
	artifact := api.ArtifactWithVersions{
		Artifact: api.Artifact{
			Number: 7, Type: api.ArtifactTypeGeneric, Name: "report", Body: "# Results\n\nPassed.\x1b]0;injected-title\x07",
			CommitOID: strings.Repeat("a", 40), Creator: &api.Actor{Login: "octo"}, UpdatedByActor: &api.Actor{Login: "hubot"},
			CreatedAt: &created, UpdatedAt: &updated, URL: "https://github.com/octo/project/pull/12/artifacts/7",
		},
		Versions: []api.Version{
			{Version: 2, Actor: &api.Actor{Login: "hubot"}, CreatedAt: &updated, CommitOID: strings.Repeat("a", 40)},
			{Version: 1, Actor: &api.Actor{Login: "octo"}, CreatedAt: &created},
		},
	}
	if err := p.View(artifact, nil, "octo/project", 12); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "report octo/project#12\nArtifact 7 • generic • commit aaaaaaa • octo created about 3 hours ago • hubot updated about 1 hour ago\n") ||
		!strings.Contains(got, "Passed.") || strings.Contains(got, "\x1b]0;injected-title") ||
		!strings.Contains(got, "Edit history\n2  hubot  about 1 hour ago   aaaaaaa  Current\n1  octo   about 3 hours ago") ||
		!strings.HasSuffix(got, "View this artifact on GitHub: https://github.com/octo/project/pull/12/artifacts/7\n") {
		t.Fatalf("unexpected rendered output: %q", got)
	}
}

func TestViewShowsEmbeddedHTMLSourceAndNeutralizesTerminalControlSequences(t *testing.T) {
	var out bytes.Buffer
	p := Printer{Out: &out, IsStdoutTTY: func() bool { return true }}
	artifact := api.ArtifactWithVersions{Artifact: api.Artifact{Number: 7, Type: api.ArtifactTypeEmbeddedHTML, Name: "report", Body: "<h1>Results</h1>\x1b]0;injected-title\x07"}}
	if err := p.View(artifact, nil, "octo/project", 12); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "Artifact 7 • embedded_html") || !strings.Contains(got, "<h1>Results</h1>") || strings.Contains(got, "\x1b]0;injected-title") {
		t.Fatalf("unexpected rendered output: %q", got)
	}
}

func TestJSONIncludesArtifactType(t *testing.T) {
	var out bytes.Buffer
	options := JSONOptions{Fields: []string{"type"}}
	if err := options.Validate(true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := options.WriteArtifact(Printer{Out: &out}, api.ArtifactWithVersions{Artifact: api.Artifact{Type: api.ArtifactTypeEmbeddedHTML}}); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "{\"type\":\"embedded_html\"}\n"; got != want {
		t.Fatalf("output=%q, want %q", got, want)
	}
}
