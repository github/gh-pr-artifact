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
	artifactName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 ._-]*[A-Za-z0-9])?$`)
	fullOID      = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

type document struct {
	Name, Body, BodyDir, Source, CommitOID, Type string
	Number                                       int
}

func attachmentDocuments(docs []document) []attachments.Document {
	result := make([]attachments.Document, len(docs))
	for i, doc := range docs {
		result[i] = attachments.Document{Markdown: doc.Body, Dir: doc.BodyDir}
	}
	return result
}

func writeDocuments(ctx context.Context, deps Dependencies, client api.Client, repo repository.Repository, pull api.PullRequest, docs []document, assets []attachments.UserAsset, status string) error {
	uploader := attachments.NewUploader(func(ctx context.Context, asset attachments.UserAsset) (string, error) {
		return client.UploadAttachment(ctx, repo, pull, asset)
	})
	for _, doc := range docs {
		if doc.Type == api.ArtifactTypeEmbeddedHTML && len(assets) > 0 {
			return errors.New("attachments are not supported for embedded HTML artifacts")
		}
	}
	var results []attachments.DocumentResult
	var err error
	if len(assets) == 0 && len(docs) > 0 && docs[0].Type == api.ArtifactTypeEmbeddedHTML {
		results = make([]attachments.DocumentResult, len(docs))
		for i, doc := range docs {
			results[i].Markdown = doc.Body
		}
	} else {
		results, err = uploader.UploadAndAttachDocuments(ctx, attachmentDocuments(docs), assets)
	}
	if len(results) != len(docs) {
		if err != nil {
			return err
		}
		return errors.New("attachment processing returned no document results")
	}
	failed := false
	p := commandPrinter(deps)
	for i, doc := range docs {
		upload := results[i]
		result := output.Result{Number: doc.Number, Name: doc.Name, Source: doc.Source}
		if upload.Err != nil && len(upload.Uploaded) == 0 {
			p.Failure(result, "save artifact", upload.Err)
			failed = true
			continue
		}
		artifact, saveErr := client.PutArtifact(ctx, repo, pull, doc.Name, upload.Markdown, doc.CommitOID, doc.Type)
		if saveErr == nil && doc.Number > 0 && artifact.Number != doc.Number {
			saveErr = fmt.Errorf("the server saved artifact %d instead of %d; the artifact may have changed concurrently", artifact.Number, doc.Number)
		}
		if saveErr != nil {
			p.Failure(result, "save artifact", errors.Join(upload.Err, saveErr))
			failed = true
			continue
		}
		result.Number = artifact.Number
		if status == "created" && !artifact.Created {
			upload.Err = errors.Join(upload.Err, errors.New("the named artifact appeared after the create check; the server updated it instead of creating it"))
			p.Partial("updated", result, repo.Owner+"/"+repo.Name, pull.Number, upload.Err)
			failed = true
			continue
		}
		if upload.Err != nil {
			p.Partial(status, result, repo.Owner+"/"+repo.Name, pull.Number, upload.Err)
			failed = true
		} else {
			p.Success(status, result, repo.Owner+"/"+repo.Name, pull.Number)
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

func ownedArtifact(artifacts []api.Artifact, number int, owner api.Actor) (api.Artifact, error) {
	artifact, err := findArtifact(artifacts, number)
	if err != nil {
		return api.Artifact{}, err
	}
	if artifact.Creator == nil || artifact.Creator.ID != owner.ID {
		return api.Artifact{}, fmt.Errorf("artifact %d is not owned by the authenticated user; the PR API only writes your own named artifacts", number)
	}
	matches := 0
	for _, other := range artifacts {
		if other.Name == artifact.Name && other.Creator != nil && other.Creator.ID == owner.ID {
			matches++
		}
	}
	if matches != 1 {
		return api.Artifact{}, fmt.Errorf("multiple artifacts match name %q and creator; the PR API cannot safely select artifact %d", artifact.Name, number)
	}
	return artifact, nil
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
	if name == "" {
		return errors.New("`--name` cannot be blank")
	}
	if !artifactName.MatchString(name) {
		return errors.New("`--name` must start and end with an ASCII letter or number and contain only ASCII letters, numbers, spaces, periods, hyphens, and underscores")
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
