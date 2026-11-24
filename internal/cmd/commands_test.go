package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
)

func writableClient() *fakeClient {
	return &fakeClient{
		resolved: api.PullRequest{Number: 12, RepositoryID: 99, HeadOID: strings.Repeat("a", 40)},
	}
}

func ownArtifact(number int, name string) api.Artifact {
	return api.Artifact{ID: int64(number), Number: number, Type: api.ArtifactTypeGeneric, Name: name, Body: "old body", CommitOID: strings.Repeat("b", 40), Creator: &api.Actor{ID: 1, Login: "octo"}}
}

func TestCreateFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	for path, body := range map[string]string{"plan (1).md": "# Plan", "results.md": "# Results"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	client := writableClient()
	command := NewRootCmd(testDependencies(&out, client), "test")
	command.SetArgs([]string{"create", "12", "plan (1).md", "results.md#test-results"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(client.written) != 2 || client.written[0].Name != "plan 1.md" || client.written[1].Name != "test-results" || client.written[1].Body != "# Results" {
		t.Fatalf("unexpected writes: %#v", client.written)
	}
	if want := "created\t7\tplan 1.md\tplan (1).md\t\ncreated\t8\ttest-results\tresults.md#test-results\t\n"; out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
}

func TestCreateChecksNamesAcrossCommits(t *testing.T) {
	for _, owner := range []int64{1, 2} {
		var out bytes.Buffer
		client := writableClient()
		existing := ownArtifact(3, "report")
		existing.Creator.ID = owner
		client.artifacts = []api.Artifact{existing}
		command := NewCreateCmd(testDependencies(&out, client))
		command.SetArgs([]string{"12", "--name", "report", "--body", "new body"})
		err := command.Execute()
		if owner == 1 {
			if err == nil || !strings.Contains(err.Error(), "already exists") || client.puts != 0 || client.uploads != 0 {
				t.Fatalf("error=%v writes=%d uploads=%d", err, client.puts, client.uploads)
			}
		} else if err != nil || client.puts != 1 {
			t.Fatalf("another creator's name blocked creation: %v", err)
		}
		if client.listOptions.CommitOID != "all" {
			t.Fatalf("did not check all commits: %#v", client.listOptions)
		}
	}
}

func TestCreateBodyFileAndStdin(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("notes.md", []byte("# Notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		flags []string
		name  string
		body  string
	}{
		{flags: []string{"--body-file", "notes.md"}, name: "notes.md", body: "# Notes"},
		{flags: []string{"--body-file", "-", "--name", "stdin-report"}, name: "stdin-report", body: "# Stdin"},
	} {
		var out bytes.Buffer
		client := writableClient()
		deps := testDependencies(&out, client)
		deps.In = io.NopCloser(strings.NewReader("# Stdin"))
		command := NewCreateCmd(deps)
		command.SetArgs(append([]string{"12"}, tt.flags...))
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if client.putBody != tt.body || client.written[0].Name != tt.name {
			t.Fatalf("unexpected write: %#v", client.written)
		}
	}
}

func TestCreateMultipleDocumentsUploadsSharedAssetOnce(t *testing.T) {
	t.Chdir(t.TempDir())
	for path, body := range map[string]string{
		"first.md":  "![First](shot.png)",
		"second.md": "![Second](shot.png)",
		"shot.png":  "image",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	client := writableClient()
	client.upload = func(_ attachments.UserAsset) (string, error) {
		return "https://github.com/user-attachments/assets/shot", nil
	}
	command := NewCreateCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "first.md", "second.md", "--attach", "shot.png"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if client.uploads != 1 || len(client.written) != 2 {
		t.Fatalf("uploads=%d writes=%#v", client.uploads, client.written)
	}
	for _, artifact := range client.written {
		if !strings.Contains(artifact.Body, "https://github.com/user-attachments/assets/shot") {
			t.Fatalf("attachment not rewritten: %s", artifact.Body)
		}
	}
}

func TestCreateReportsConcurrentUpdate(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	client.putUpdated = true
	command := NewCreateCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "--name", "report", "--body", "new body"})
	err := command.Execute()
	if !errors.Is(err, ErrSilent) || !strings.HasPrefix(out.String(), "updated\t7\treport\t\t") || !strings.Contains(out.String(), "instead of creating") {
		t.Fatalf("error=%v output=%q", err, out.String())
	}
}

func TestCreateExplicitUnassociatedCommit(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	command := NewCreateCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "--name", "report", "--body", "body", "--commit", ""})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if client.putCommit != "" {
		t.Fatalf("unexpected association: %s", client.putCommit)
	}
}

func TestEdit(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name   string
		flags  []string
		body   string
		commit string
	}{
		{name: "replace body and retain commit", flags: []string{"--body", "replacement"}, body: "replacement", commit: strings.Repeat("b", 40)},
		{name: "change commit", flags: []string{"--commit", strings.Repeat("c", 40)}, body: "old body", commit: strings.Repeat("c", 40)},
		{name: "remove association", flags: []string{"--commit", ""}, body: "old body"},
		{name: "append attachment", flags: []string{"--attach", "shot.png"}, body: "old body\n\n![shot](https://github.com/user-attachments/assets/shot)", commit: strings.Repeat("b", 40)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			client := writableClient()
			client.artifacts = []api.Artifact{ownArtifact(7, "report")}
			client.artifact = client.artifacts[0]
			client.upload = func(_ attachments.UserAsset) (string, error) {
				return "https://github.com/user-attachments/assets/shot", nil
			}
			command := NewEditCmd(testDependencies(&out, client))
			command.SetArgs(append([]string{"12", "7"}, tt.flags...))
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if client.putBody != tt.body || client.putCommit != tt.commit || client.written[0].Name != "report" {
				t.Fatalf("unexpected edit: %#v", client.written)
			}
			if out.String() != "updated\t7\treport\t\t\n" || client.listOptions.CommitOID != "all" {
				t.Fatalf("output=%q lookup=%#v", out.String(), client.listOptions)
			}
		})
	}
}

func TestEditPreservesEmbeddedHTMLType(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	existing := ownArtifact(7, "html-report")
	existing.Type = api.ArtifactTypeEmbeddedHTML
	existing.Body = "<h1>Old</h1>"
	client.artifacts = []api.Artifact{existing}
	command := NewEditCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--body", "<h1>Updated</h1>"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(client.written) != 1 || client.written[0].Type != api.ArtifactTypeEmbeddedHTML || client.putBody != "<h1>Updated</h1>" {
		t.Fatalf("unexpected update: %#v", client.written)
	}
}

func TestMutationsRefuseUnownedMissingAndAmbiguousArtifacts(t *testing.T) {
	foreign := ownArtifact(7, "report")
	foreign.Creator.ID = 2
	for _, artifacts := range [][]api.Artifact{
		nil,
		{foreign},
		{ownArtifact(7, "report"), ownArtifact(8, "report")},
	} {
		for _, action := range []string{"edit", "delete"} {
			var out bytes.Buffer
			client := writableClient()
			client.artifacts = artifacts
			command := NewRootCmd(testDependencies(&out, client), "test")
			args := []string{action, "12", "7"}
			if action == "edit" {
				args = append(args, "--body", "replacement")
			} else {
				args = append(args, "--yes")
			}
			command.SetArgs(args)
			if err := command.Execute(); err == nil || client.puts != 0 || len(client.deleted) != 0 || client.uploads != 0 {
				t.Fatalf("%s error=%v writes=%d deletes=%v", action, err, client.puts, client.deleted)
			}
		}
	}
}

func TestMutationsRefuseUnknownIdentity(t *testing.T) {
	for _, args := range [][]string{
		{"create", "12", "--name", "report", "--body", "body"},
		{"edit", "12", "7", "--body", "body"},
		{"delete", "12", "7", "--yes"},
	} {
		var out bytes.Buffer
		cause := errors.New("identity unavailable")
		client := writableClient()
		client.userErr = cause
		client.artifacts = []api.Artifact{ownArtifact(7, "report")}
		command := NewRootCmd(testDependencies(&out, client), "test")
		command.SetArgs(args)
		if err := command.Execute(); !errors.Is(err, cause) || client.puts != 0 || client.uploads != 0 || len(client.deleted) != 0 {
			t.Fatalf("error=%v writes=%d uploads=%d deletes=%v", err, client.puts, client.uploads, client.deleted)
		}
	}
}

func TestEditReportsChangedIdentity(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	client.artifacts = []api.Artifact{ownArtifact(7, "report")}
	client.artifact = ownArtifact(8, "report")
	command := NewEditCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--body", "replacement"})
	if err := command.Execute(); !errors.Is(err, ErrSilent) || !strings.Contains(out.String(), "server saved artifact 8 instead of 7") {
		t.Fatalf("error=%v output=%q", err, out.String())
	}
}

func TestView(t *testing.T) {
	created := time.Date(2026, 11, 5, 19, 0, 0, 0, time.UTC)
	artifact := ownArtifact(7, "report")
	artifact.CreatedAt, artifact.UpdatedAt = &created, &created
	for _, tt := range []struct {
		name  string
		flags []string
		want  string
	}{
		{name: "raw", want: "name:\treport\nnumber:\t7\ntype:\tgeneric\ncommit:\t" + strings.Repeat("b", 40) + "\ncreator:\tocto\ncreated:\t2026-11-05T19:00:00Z\nupdated:\t2026-11-05T19:00:00Z\n--\nold body\n"},
		{name: "JSON", flags: []string{"--json", "number,name"}, want: "{\"name\":\"report\",\"number\":7}\n"},
		{name: "jq", flags: []string{"--json", "body", "--jq", ".body"}, want: "old body\n"},
		{name: "template", flags: []string{"--json", "number,name", "--template", "{{.number}} {{.name}}\n"}, want: "7 report\n"},
		{name: "empty template", flags: []string{"--json", "name", "--template", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			client := &fakeClient{artifacts: []api.Artifact{artifact}}
			command := NewViewCmd(testDependencies(&out, client))
			command.SetArgs(append([]string{"https://git.example.com/team/project/pull/12", "7"}, tt.flags...))
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want || client.listRepo.Host != "git.example.com" || client.listOptions.CommitOID != "all" {
				t.Fatalf("output=%q target=%#v options=%#v", out.String(), client.listRepo, client.listOptions)
			}
		})
	}
}

func TestViewMissingAndNullableFields(t *testing.T) {
	var out bytes.Buffer
	client := &fakeClient{artifacts: []api.Artifact{{Number: 7, Name: "report"}}}
	command := NewViewCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--json", "commitOid,creator,createdAt,updatedAt"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "{\"commitOid\":null,\"createdAt\":null,\"creator\":null,\"updatedAt\":null}\n" {
		t.Fatalf("unexpected nullable fields: %q", out.String())
	}
	out.Reset()
	command = NewViewCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "8"})
	if err := command.Execute(); err == nil || out.Len() != 0 {
		t.Fatalf("error=%v output=%q", err, out.String())
	}
}

func TestDelete(t *testing.T) {
	for _, tty := range []bool{false, true} {
		var out, errOut bytes.Buffer
		client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report"), ownArtifact(8, "plan")}}
		deps := testDependencies(&out, client)
		deps.ErrOut = &errOut
		deps.IsStdoutTTY = func() bool { return tty }
		command := NewDeleteCmd(deps)
		command.SetArgs([]string{"12", "7", "8", "7", "--yes"})
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(client.deleted, []string{"report", "plan"}) || out.Len() != 0 {
			t.Fatalf("deletes=%v stdout=%q", client.deleted, out.String())
		}
		if tty {
			if !strings.Contains(errOut.String(), "Deleted artifact 7 (report) from octo/project#12") {
				t.Fatalf("stderr=%q", errOut.String())
			}
		} else if errOut.Len() != 0 {
			t.Fatalf("unexpected piped success output: %q", errOut.String())
		}
	}
}

func TestDeleteConfirmation(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		var out bytes.Buffer
		client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report")}}
		deps := testDependencies(&out, client)
		deps.CanPrompt = func() bool { return true }
		prompted := false
		deps.Confirm = func(prompt string, defaultValue bool) (bool, error) {
			prompted = true
			if defaultValue || !strings.Contains(prompt, "7 (report)") || !strings.Contains(prompt, "octo/project#12") {
				t.Fatalf("unsafe confirmation: %s default=%v", prompt, defaultValue)
			}
			return confirm, nil
		}
		command := NewDeleteCmd(deps)
		command.SetArgs([]string{"12", "7"})
		err := command.Execute()
		if !prompted || (confirm && err != nil) || (!confirm && (err == nil || len(client.deleted) != 0)) {
			t.Fatalf("confirmed=%v prompted=%v error=%v deletes=%v", confirm, prompted, err, client.deleted)
		}
	}
}

func TestDeleteReportsPartialFailure(t *testing.T) {
	var out, errOut bytes.Buffer
	client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report")}}
	deps := testDependencies(&out, client)
	deps.ErrOut = &errOut
	command := NewDeleteCmd(deps)
	command.SetArgs([]string{"12", "7", "8", "--yes"})
	if err := command.Execute(); !errors.Is(err, ErrSilent) {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(client.deleted, []string{"report"}) || !strings.Contains(errOut.String(), "8: artifact 8 was not found") || out.Len() != 0 {
		t.Fatalf("deletes=%v stdout=%q stderr=%q", client.deleted, out.String(), errOut.String())
	}
}

func TestDeleteDoesNotPromptOrDeleteAfterFailedLookup(t *testing.T) {
	var out bytes.Buffer
	client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report")}}
	deps := testDependencies(&out, client)
	deps.CanPrompt = func() bool { return true }
	deps.Confirm = func(string, bool) (bool, error) {
		t.Fatal("prompted after a failed lookup")
		return false, nil
	}
	command := NewDeleteCmd(deps)
	command.SetArgs([]string{"12", "7", "8"})
	if err := command.Execute(); !errors.Is(err, ErrSilent) || len(client.deleted) != 0 || !strings.Contains(out.String(), "No artifacts were deleted.") {
		t.Fatalf("error=%v deletes=%v output=%q", err, client.deleted, out.String())
	}
}

func TestCommandValidationBeforeRemoteWork(t *testing.T) {
	for _, args := range [][]string{
		{"upsert", "12", "--name", "report", "--body", "body"},
		{"create", "12"},
		{"create", "12", "--body", "body"},
		{"create", "12", "--name", "report", "--body", "body", "--body-file", "-"},
		{"create", "12", "--type", "unsupported", "--name", "report", "--body", "body"},
		{"create", "12", "one.md", "two.md", "--name", "report"},
		{"edit", "12", "7"},
		{"edit", "12", "bad", "--body", "body"},
		{"edit", "12", "7", "--name", "new name"},
		{"delete", "12", "7"},
		{"delete", "12", "bad", "--yes"},
		{"view", "12", "7", "--jq", ".body"},
		{"view", "12", "7", "--jq", ""},
		{"view", "12", "7", "--json", "bogus"},
		{"list", "12", "--json"},
		{"list", "12", "--limit", "0"},
		{"list", "12", "--commit", "short"},
		{"list", "12", "--json", "body", "--jq", ".body", "--template", "{{.}}"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out bytes.Buffer
			deps := testDependencies(&out, &fakeClient{})
			deps.ClientFactory = func(string) (api.Client, error) {
				t.Fatal("remote client created before local validation")
				return nil, nil
			}
			command := NewRootCmd(deps, "test")
			command.SetArgs(args)
			if err := command.Execute(); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestListFormattingAndSelectors(t *testing.T) {
	for _, tt := range []struct {
		flags     []string
		artifacts []api.Artifact
		want      string
	}{
		{flags: []string{"--json", "number,name", "--jq", ".[].name"}, artifacts: []api.Artifact{ownArtifact(7, "report")}, want: "report\n"},
		{flags: []string{"--json", "number"}, want: "[]\n"},
		{flags: []string{"--json", "number,name", "--template", "{{range .}}{{.number}} {{.name}}\n{{end}}"}, artifacts: []api.Artifact{ownArtifact(7, "report")}, want: "7 report\n"},
	} {
		var out bytes.Buffer
		client := &fakeClient{artifacts: tt.artifacts}
		command := NewRootCmd(testDependencies(&out, client), "test")
		command.SetArgs(append([]string{"ls", "12", "--commit", "all", "--limit", "1"}, tt.flags...))
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if out.String() != tt.want || client.listOptions.CommitOID != "all" || client.listOptions.Limit != 1 {
			t.Fatalf("output=%q options=%#v", out.String(), client.listOptions)
		}
	}
}
