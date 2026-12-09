package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/github/gh-pr-artifact/internal/api"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/output"
)

var (
	artifactName = regexp.MustCompile(`^[\p{L}\p{N}]\p{M}*(?:[ ._-]*[\p{L}\p{N}]\p{M}*)*$`)
	asciiDigits  = regexp.MustCompile(`^[0-9]+$`)
	fullOID      = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

// maxNameLength is the API's limit on artifact names, in characters.
const maxNameLength = 231

type document struct {
	Name, Body, BodyDir, Source, CommitOID, Type string
}

func supportsAttachments(artifactType string) bool {
	return artifactType == api.ArtifactTypeGeneric
}

// writeDocuments uploads attachments for the Markdown documents, then creates
// or updates every document by name.
func writeDocuments(ctx context.Context, deps Dependencies, client api.Client, repo repository.Repository, pull api.PullRequest, docs []document, assets []attachments.UserAsset) error {
	results := make([]attachments.DocumentResult, len(docs))
	for i, doc := range docs {
		results[i].Markdown = doc.Body
	}
	if len(assets) > 0 {
		var markdown []attachments.Document
		var indexes []int
		for i, doc := range docs {
			if supportsAttachments(doc.Type) {
				markdown = append(markdown, attachments.Document{Markdown: doc.Body, Dir: doc.BodyDir})
				indexes = append(indexes, i)
			}
		}
		uploader := attachments.NewUploader(func(ctx context.Context, asset attachments.UserAsset) (string, error) {
			return client.UploadAttachment(ctx, repo, pull, asset)
		})
		uploaded, err := uploader.UploadAndAttachDocuments(ctx, markdown, assets)
		if len(uploaded) != len(markdown) {
			if err != nil {
				return err
			}
			return errors.New("attachment processing returned no document results")
		}
		for j, result := range uploaded {
			results[indexes[j]] = result
		}
	}

	failed := false
	p := commandPrinter(deps)
	fullName := repo.Owner + "/" + repo.Name
	for i, doc := range docs {
		upload := results[i]
		result := output.Result{Name: doc.Name, Source: doc.Source}
		action := "publish artifact from " + doc.Source
		if doc.Source == "" {
			action = fmt.Sprintf("publish artifact (%s)", doc.Name)
		} else if doc.Source == "-" {
			action = "publish artifact from standard input"
		}
		if upload.Err != nil && len(upload.Uploaded) == 0 {
			p.Failure(result, action, upload.Err)
			failed = true
			continue
		}
		artifact, err := client.PutArtifact(ctx, repo, pull, doc.Name, upload.Markdown, doc.CommitOID, doc.Type)
		if err != nil {
			p.Failure(result, action, errors.Join(upload.Err, err))
			failed = true
			continue
		}
		result.Number = artifact.Number
		status := "updated"
		if artifact.Created {
			status = "created"
		}
		message := output.Message(status, result, fullName, pull.Number)
		if upload.Err != nil {
			p.Partial(status, result, message, upload.Err)
			failed = true
		} else {
			p.Success(status, result, message)
		}
	}
	if failed {
		return ErrSilent
	}
	return nil
}

func commandPrinter(deps Dependencies) output.Printer {
	return output.Printer{
		Out:           deps.Out,
		ErrOut:        deps.ErrOut,
		IsStdoutTTY:   deps.IsStdoutTTY,
		TerminalWidth: deps.TerminalWidth,
	}
}

func validateCommit(value string, allowSelectors bool) error {
	if value == "" || fullOID.MatchString(value) || (allowSelectors && (value == "all" || value == "current")) {
		return nil
	}
	if allowSelectors {
		return errors.New("`--commit` must be a full 40 or 64 character lowercase hex OID, current, or all")
	}
	return errors.New("`--commit` must be a full 40 or 64 character lowercase hex OID")
}

func findArtifact(artifacts []api.Artifact, number int) (api.Artifact, error) {
	for _, artifact := range artifacts {
		if artifact.Number == number {
			return artifact, nil
		}
	}
	return api.Artifact{}, fmt.Errorf("artifact %d was not found", number)
}

func validateName(name string) error {
	switch {
	case name == "":
		return errors.New("`--name` cannot be blank")
	case utf8.RuneCountInString(name) > maxNameLength:
		return fmt.Errorf("artifact name %q is longer than %d characters", name, maxNameLength)
	case asciiDigits.MatchString(name):
		return fmt.Errorf("artifact name %q cannot be only digits, which select artifacts by number", name)
	case !artifactName.MatchString(name):
		return fmt.Errorf("invalid artifact name %q: names must start with a letter or number, end with a letter, number, or combining mark, and contain only letters, numbers, combining marks, spaces, periods, hyphens, and underscores", name)
	}
	return nil
}

func readBody(body, bodyFile string, fromFile bool, stdin io.ReadCloser) (string, string, string, error) {
	if !fromFile {
		if err := validateBody(body, "body"); err != nil {
			return "", "", "", err
		}
		return body, "", "", nil
	}

	var data []byte
	var err error
	if bodyFile == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(bodyFile)
	}
	if err != nil {
		return "", "", "", fmt.Errorf("failed to read artifact body from %s: %w", sourceName(bodyFile), err)
	}
	body = string(data)
	if err := validateBody(body, sourceName(bodyFile)); err != nil {
		return "", "", "", err
	}
	if bodyFile == "-" {
		return body, "", "-", nil
	}
	absolute, err := filepath.Abs(bodyFile)
	if err != nil {
		return "", "", "", err
	}
	return body, filepath.Dir(absolute), bodyFile, nil
}

func validateBody(body, source string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("artifact %s is empty", source)
	}
	if !utf8.ValidString(body) || strings.ContainsRune(body, '\x00') {
		return fmt.Errorf("artifact %s is not valid text", source)
	}
	return nil
}

func sourceName(path string) string {
	if path == "-" {
		return "standard input"
	}
	return path
}
