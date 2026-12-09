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

func TestPublishFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	for path, body := range map[string]string{"plan (1).md": "# Plan", "results.md": "# Results"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	client := writableClient()
	command := NewRootCmd(testDependencies(&out, client), "test")
	command.SetArgs([]string{"publish", "12", "plan (1).md", "results.md#test-results"})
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

func TestPublishCreatesOrUpdatesByNameWithoutPreflight(t *testing.T) {
	for _, tt := range []struct {
		updated bool
		want    string
	}{
		{want: "created\t7\treport\t\t\n"},
		{updated: true, want: "updated\t7\treport\t\t\n"},
	} {
		var out bytes.Buffer
		client := writableClient()
		client.putUpdated = tt.updated
		client.userErr = errors.New("GET /user unavailable")
		client.listErr = errors.New("listing unavailable")
		command := NewPublishCmd(testDependencies(&out, client))
		command.SetArgs([]string{"12", "--name", "report", "--body", "new body"})
		if err := command.Execute(); err != nil || out.String() != tt.want || client.puts != 1 {
			t.Fatalf("error=%v output=%q writes=%d", err, out.String(), client.puts)
		}
	}
}

func TestPublishBodyFileAndStdin(t *testing.T) {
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
		command := NewPublishCmd(deps)
		command.SetArgs(append([]string{"12"}, tt.flags...))
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if client.putBody != tt.body || client.written[0].Name != tt.name {
			t.Fatalf("unexpected write: %#v", client.written)
		}
	}
}

func TestPublishMultipleDocumentsUploadsSharedAssetOnce(t *testing.T) {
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
	command := NewPublishCmd(testDependencies(&out, client))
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

func TestPublishReportsTypeConflict(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	client.putErr = errors.New("Artifact type cannot be changed")
	command := NewPublishCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "--name", "report", "--body", "new body"})
	if err := command.Execute(); !errors.Is(err, ErrSilent) || out.String() != "failed\t\treport\t\tArtifact type cannot be changed\n" {
		t.Fatalf("error=%v output=%q", err, out.String())
	}
}

func TestPublishExplicitUnassociatedCommit(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	command := NewPublishCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "--name", "report", "--body", "body", "--commit", ""})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if client.putCommit != "" {
		t.Fatalf("unexpected association: %s", client.putCommit)
	}
}

func artifactWithVersions(number int, name string) api.ArtifactWithVersions {
	first := time.Date(2026, 11, 5, 19, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	artifact := ownArtifact(number, name)
	artifact.CreatedAt, artifact.UpdatedAt = &first, &second
	artifact.UpdatedByActor = &api.Actor{ID: 2, Login: "hubot"}
	artifact.URL = "https://github.com/octo/project/pull/12/artifacts/7"
	return api.ArtifactWithVersions{
		Artifact: artifact,
		Versions: []api.Version{
			{Version: 2, Name: name, Body: artifact.Body, CommitOID: artifact.CommitOID, Actor: artifact.UpdatedByActor, CreatedAt: &second},
			{Version: 1, Name: name, Body: "first body", Actor: artifact.Creator, CreatedAt: &first},
		},
	}
}

func TestEdit(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := func(value string) *string { return &value }
	for _, tt := range []struct {
		name   string
		args   []string
		update api.ArtifactUpdate
		want   string
	}{
		{name: "replace body and keep commit", args: []string{"12", "7", "--body", "replacement"}, update: api.ArtifactUpdate{Body: body("replacement")}, want: "updated\t7\treport\t\t\n"},
		{name: "change commit only", args: []string{"12", "7", "--commit", strings.Repeat("c", 40)}, update: api.ArtifactUpdate{CommitOID: body(strings.Repeat("c", 40))}, want: "updated\t7\treport\t\t\n"},
		{name: "append attachment", args: []string{"12", "7", "--attach", "shot.png"}, update: api.ArtifactUpdate{Body: body("old body\n\n![shot](https://github.com/user-attachments/assets/shot)")}, want: "updated\t7\treport\t\t\n"},
		{name: "artifact URL", args: []string{"https://github.com/octo/project/pull/12/artifacts/7", "--body", "replacement"}, update: api.ArtifactUpdate{Body: body("replacement")}, want: "updated\t7\treport\t\t\n"},
		{name: "restore version", args: []string{"12", "7", "--restore-version", "1"}, update: api.ArtifactUpdate{Body: body("first body")}, want: "restored\t7\treport\t\t\n"},
		{name: "restore current version", args: []string{"12", "7", "--restore-version", "2"}, want: "skipped\t7\treport\t\talready matches version 2\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			client := writableClient()
			client.got = artifactWithVersions(7, "report")
			client.got.Creator.ID = 2
			client.upload = func(_ attachments.UserAsset) (string, error) {
				return "https://github.com/user-attachments/assets/shot", nil
			}
			command := NewEditCmd(testDependencies(&out, client))
			command.SetArgs(tt.args)
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Fatalf("output %q, want %q", out.String(), tt.want)
			}
			if tt.update == (api.ArtifactUpdate{}) {
				if len(client.updates) != 0 {
					t.Fatalf("unexpected update: %#v", client.updates)
				}
				return
			}
			if len(client.updates) != 1 || client.updateID != "7" || !reflect.DeepEqual(client.updates[0], tt.update) || client.puts != 0 {
				t.Fatalf("updates=%#v id=%q puts=%d", client.updates, client.updateID, client.puts)
			}
		})
	}
}

func TestEditByName(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	foreign := ownArtifact(8, "report")
	foreign.Creator.ID = 2
	for _, tt := range []struct {
		name   string
		flags  []string
		lookup bool
		want   string
	}{
		{name: "body goes straight to the update", flags: []string{"--body", "replacement"}, want: "updated\t7\treport\t\t\n"},
		{name: "attachments look up the caller's artifact", flags: []string{"--attach", "shot.png"}, lookup: true, want: "updated\t7\treport\t\t\n"},
		{name: "restore looks up the caller's artifact", flags: []string{"--restore-version", "1"}, lookup: true, want: "restored\t7\treport\t\t\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			client := writableClient()
			client.got = artifactWithVersions(7, "report")
			client.artifacts = []api.Artifact{foreign, client.got.Artifact}
			client.userErr = errors.New("GET /user unavailable")
			if tt.lookup {
				client.userErr = nil
			}
			client.upload = func(attachments.UserAsset) (string, error) {
				return "https://github.com/user-attachments/assets/shot", nil
			}
			command := NewEditCmd(testDependencies(&out, client))
			command.SetArgs(append([]string{"12", "report"}, tt.flags...))
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want || client.updateID != "report" || len(client.updates) != 1 {
				t.Fatalf("output=%q id=%q updates=%#v", out.String(), client.updateID, client.updates)
			}
			if wantGet := map[bool]int{true: 7}[tt.lookup]; client.getNumber != wantGet {
				t.Fatalf("got artifact %d, want %d", client.getNumber, wantGet)
			}
		})
	}
}

func TestEditByNameRefusesMissingOrAmbiguousLookup(t *testing.T) {
	for _, artifacts := range [][]api.Artifact{nil, {ownArtifact(7, "report"), ownArtifact(8, "report")}} {
		var out bytes.Buffer
		client := writableClient()
		client.artifacts = artifacts
		command := NewEditCmd(testDependencies(&out, client))
		command.SetArgs([]string{"12", "report", "--restore-version", "1"})
		if err := command.Execute(); !errors.Is(err, ErrSilent) || len(client.updates) != 0 || !strings.HasPrefix(out.String(), "failed\t\treport\t\t") {
			t.Fatalf("error=%v output=%q updates=%#v", err, out.String(), client.updates)
		}
	}
}

func TestEditRefusesAttachmentsForEmbeddedHTML(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("shot.png", []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	client := writableClient()
	client.got = artifactWithVersions(7, "html-report")
	client.got.Type = api.ArtifactTypeEmbeddedHTML
	command := NewEditCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--attach", "shot.png"})
	if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "HTML") || len(client.updates) != 0 || client.uploads != 0 {
		t.Fatalf("error=%v updates=%#v uploads=%d", err, client.updates, client.uploads)
	}
}

func TestEditReportsMissingArtifact(t *testing.T) {
	var out bytes.Buffer
	client := writableClient()
	client.got = artifactWithVersions(8, "report")
	command := NewEditCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--body", "replacement"})
	if err := command.Execute(); !errors.Is(err, ErrSilent) || out.String() != "failed\t7\t\t\tNot Found\n" || len(client.updates) != 0 {
		t.Fatalf("error=%v output=%q updates=%#v", err, out.String(), client.updates)
	}
}

func TestView(t *testing.T) {
	artifact := artifactWithVersions(7, "report")
	oid := strings.Repeat("b", 40)
	for _, tt := range []struct {
		name  string
		flags []string
		want  string
	}{
		{name: "raw", want: "name:\treport\nnumber:\t7\nversion:\t2\ntype:\tgeneric\ncommit:\t" + oid + "\ncreator:\tocto\ncreated:\t2026-11-05T19:00:00Z\nupdated-by:\thubot\nupdated:\t2026-11-05T20:00:00Z\nurl:\thttps://github.com/octo/project/pull/12/artifacts/7\n--\nold body\n"},
		{name: "earlier version", flags: []string{"--version", "1"}, want: "name:\treport\nnumber:\t7\nversion:\t1\ntype:\tgeneric\ncommit:\t\ncreator:\tocto\ncreated:\t2026-11-05T19:00:00Z\nupdated-by:\tocto\nupdated:\t2026-11-05T19:00:00Z\nurl:\thttps://github.com/octo/project/pull/12/artifacts/7\n--\nfirst body\n"},
		{name: "JSON", flags: []string{"--json", "number,name,updatedByActor,url"}, want: `{"name":"report","number":7,"updatedByActor":{"id":2,"login":"hubot"},"url":"https://github.com/octo/project/pull/12/artifacts/7"}` + "\n"},
		{name: "versions", flags: []string{"--json", "versions", "--jq", ".versions[] | [.version, .commitOid, .actor.login] | @tsv"}, want: "2\t" + oid + "\thubot\n1\t\tocto\n"},
		{name: "jq", flags: []string{"--json", "body", "--jq", ".body"}, want: "old body\n"},
		{name: "template", flags: []string{"--json", "number,name", "--template", "{{.number}} {{.name}}\n"}, want: "7 report\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			client := &fakeClient{got: artifact}
			command := NewViewCmd(testDependencies(&out, client))
			command.SetArgs(append([]string{"https://git.example.com/team/project/pull/12/artifacts/7"}, tt.flags...))
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want || client.listRepo.Host != "git.example.com" || client.getNumber != 7 {
				t.Fatalf("output=%q target=%#v number=%d", out.String(), client.listRepo, client.getNumber)
			}
		})
	}
}

func TestViewWebAndMissingVersion(t *testing.T) {
	var out bytes.Buffer
	client := &fakeClient{got: artifactWithVersions(7, "report")}
	deps := testDependencies(&out, client)
	var opened string
	deps.Browse = func(url string) error {
		opened = url
		return nil
	}
	command := NewViewCmd(deps)
	command.SetArgs([]string{"12", "7", "--web"})
	if err := command.Execute(); err != nil || opened != "https://github.com/octo/project/pull/12/artifacts/7" || out.Len() != 0 {
		t.Fatalf("error=%v opened=%q output=%q", err, opened, out.String())
	}
	command = NewViewCmd(deps)
	command.SetArgs([]string{"12", "7", "--version", "5"})
	if err := command.Execute(); err == nil || err.Error() != "version 5 not found for artifact 7" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestViewNullableFields(t *testing.T) {
	var out bytes.Buffer
	client := &fakeClient{got: api.ArtifactWithVersions{Artifact: api.Artifact{Number: 7, Name: "report"}}}
	command := NewViewCmd(testDependencies(&out, client))
	command.SetArgs([]string{"12", "7", "--json", "commitOid,creator,createdAt,updatedAt,updatedByActor,versions"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if out.String() != `{"commitOid":null,"createdAt":null,"creator":null,"updatedAt":null,"updatedByActor":null,"versions":[]}`+"\n" {
		t.Fatalf("unexpected nullable fields: %q", out.String())
	}
}

func TestDelete(t *testing.T) {
	foreign := ownArtifact(8, "plan")
	foreign.Creator.ID = 2
	for _, tty := range []bool{false, true} {
		var out, errOut bytes.Buffer
		client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report"), foreign}}
		deps := testDependencies(&out, client)
		deps.ErrOut = &errOut
		deps.IsStdoutTTY = func() bool { return tty }
		command := NewDeleteCmd(deps)
		command.SetArgs([]string{"12", "7", "8", "--yes"})
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(client.deleted, []string{"7", "8"}) || out.Len() != 0 {
			t.Fatalf("deletes=%v stdout=%q", client.deleted, out.String())
		}
		if tty {
			if !strings.Contains(errOut.String(), "Deleted artifact 8 (plan) from octo/project#12") {
				t.Fatalf("stderr=%q", errOut.String())
			}
		} else if errOut.Len() != 0 {
			t.Fatalf("unexpected piped success output: %q", errOut.String())
		}
	}
}

func TestDeleteByName(t *testing.T) {
	for _, tty := range []bool{false, true} {
		var out, errOut bytes.Buffer
		client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report")}, userErr: errors.New("GET /user unavailable")}
		deps := testDependencies(&out, client)
		deps.ErrOut = &errOut
		deps.IsStdoutTTY = func() bool { return tty }
		command := NewDeleteCmd(deps)
		command.SetArgs([]string{"12", "test results", "7", "--yes"})
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(client.deleted, []string{"test results", "7"}) || out.Len() != 0 {
			t.Fatalf("deletes=%v stdout=%q", client.deleted, out.String())
		}
		if tty && !strings.Contains(errOut.String(), "✓ Deleted artifact \"test results\" from octo/project#12\n✓ Deleted artifact 7 (report) from octo/project#12\n") {
			t.Fatalf("stderr=%q", errOut.String())
		}
	}
}

func TestDeleteConfirmation(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		var out bytes.Buffer
		client := &fakeClient{artifacts: []api.Artifact{ownArtifact(7, "report"), ownArtifact(8, "plan")}}
		deps := testDependencies(&out, client)
		deps.CanPrompt = func() bool { return true }
		prompted := false
		deps.Confirm = func(prompt string, defaultValue bool) (bool, error) {
			prompted = true
			if defaultValue || prompt != "Delete artifacts 7 (report) and 8 (plan) from octo/project#12?" {
				t.Fatalf("unsafe confirmation: %s default=%v", prompt, defaultValue)
			}
			return confirm, nil
		}
		command := NewDeleteCmd(deps)
		command.SetArgs([]string{"https://github.com/octo/project/pull/12/artifacts/7", "https://github.com/octo/project/pull/12/artifacts/8"})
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
	if !reflect.DeepEqual(client.deleted, []string{"7"}) || !strings.Contains(errOut.String(), "8: artifact 8 was not found") || out.Len() != 0 {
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
		{"publish", "12"},
		{"publish", "12", "--body", "body"},
		{"publish", "12", "--name", "report", "--body", "body", "--body-file", "-"},
		{"publish", "12", "--type", "unsupported", "--name", "report", "--body", "body"},
		{"publish", "12", "one.md", "two.md", "--name", "report"},
		{"publish", "12", "--name", "123", "--body", "body"},
		{"edit", "12", "7"},
		{"edit", "12"},
		{"edit", "12", "bad/name", "--body", "body"},
		{"edit", "12", "0", "--body", "body"},
		{"edit", "12", "7", "--name", "new name"},
		{"edit", "12", "7", "--commit", ""},
		{"edit", "12", "7", "--restore-version", "1", "--body", "body"},
		{"edit", "12", "7", "--restore-version", "0"},
		{"delete", "12", "7"},
		{"delete", "12", "bad/name", "--yes"},
		{"delete", "12", "report", "report", "--yes"},
		{"delete", "12", "7", "7", "--yes"},
		{"delete", "https://github.com/octo/project/pull/12/artifacts/7", "https://github.com/octo/project/pull/13/artifacts/8", "--yes"},
		{"view", "12", "report"},
		{"view", "12", "7", "--version", "1", "--json", "body"},
		{"view", "12", "7", "--version", "1", "--web"},
		{"view", "https://github.com/octo/project/pull/12/files", "--json", "body"},
		{"view", "12", "7", "--jq", ".body"},
		{"view", "12", "7", "--jq", ""},
		{"view", "12", "7", "--json", "bogus"},
		{"list", "12", "--json"},
		{"list", "12", "--limit", "0"},
		{"list", "12", "--commit", "short"},
		{"list", "12", "--type", "link"},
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
