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

	"github.com/cli/go-gh/v2/pkg/auth"
	"github.com/github/gh-pr-artifact/internal/attachments"
	"github.com/github/gh-pr-artifact/internal/output"
	"github.com/github/gh-pr-artifact/internal/target"
	"github.com/spf13/cobra"
)

var (
	artifactName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 ._-]*[A-Za-z0-9])?$`)
	fullOID      = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

// UpsertOptions holds flags and dependencies for upsert.
type UpsertOptions struct {
	Deps Dependencies

	TargetArg string
	Repo      string
	Name      string
	Body      string
	BodyFile  string
	CommitOID string
	Assets    []attachments.UserAsset
	BodyDir   string
	Source    string
}

// NewUpsertCmd builds the upsert command.
func NewUpsertCmd(deps Dependencies, runF func(context.Context, *UpsertOptions) error) *cobra.Command {
	options := &UpsertOptions{Deps: deps}
	var attachFlag *attachments.Flag

	command := &cobra.Command{
		Use:   "upsert <pull-request-number-or-url>",
		Short: "Create or replace a named pull request artifact",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			options.TargetArg = args[0]
			bodySet := command.Flags().Changed("body")
			bodyFileSet := command.Flags().Changed("body-file")
			if bodySet == bodyFileSet {
				return errors.New("specify exactly one of `--body` or `--body-file`")
			}
			if err := validateName(options.Name); err != nil {
				return err
			}
			body, dir, source, err := readBody(options.Body, options.BodyFile, bodyFileSet, deps.In)
			if err != nil {
				return err
			}
			options.Body, options.BodyDir, options.Source = body, dir, source
			if options.CommitOID != "" && !fullOID.MatchString(options.CommitOID) {
				return errors.New("`--commit` must be a full 40 or 64 character lowercase hex OID")
			}
			options.Assets, err = attachFlag.UserAssets()
			if err != nil {
				return err
			}
			if err := attachments.Validate(options.Body, options.BodyDir, options.Assets); err != nil {
				return err
			}
			if runF != nil {
				return runF(command.Context(), options)
			}
			return upsertRun(command.Context(), options)
		},
	}

	command.Flags().StringVarP(&options.Repo, "repo", "R", "", "Select another repository using the `[HOST/]OWNER/REPO` format")
	command.Flags().StringVar(&options.Name, "name", "", "Artifact name")
	command.Flags().StringVarP(&options.Body, "body", "b", "", "Complete Markdown artifact body")
	command.Flags().StringVarP(&options.BodyFile, "body-file", "F", "", "Read the complete Markdown body from `file` (use \"-\" for standard input)")
	command.Flags().StringVar(&options.CommitOID, "commit", "", "Associate the artifact with a full commit `OID` (defaults to the pull request head)")
	attachFlag = attachments.AddFlag(command)
	_ = command.MarkFlagRequired("name")
	return command
}

func upsertRun(ctx context.Context, options *UpsertOptions) error {
	targetPull, err := target.Resolve(options.TargetArg, options.Repo, options.Deps.CurrentRepo)
	if err != nil {
		return err
	}
	if len(options.Assets) > 0 && auth.IsEnterprise(targetPull.Repository.Host) {
		return errors.New("attaching files is not supported on GitHub Enterprise Server")
	}

	client, err := options.Deps.ClientFactory(targetPull.Repository.Host)
	if err != nil {
		printer(options).Failure(output.Result{Name: options.Name, Source: options.Source}, "save artifact", err)
		return ErrSilent
	}
	resolved, err := client.ResolvePullRequest(ctx, targetPull.Repository, targetPull.Number)
	if err != nil {
		printer(options).Failure(output.Result{Name: options.Name, Source: options.Source}, "save artifact", err)
		return ErrSilent
	}
	commitOID := options.CommitOID
	if commitOID == "" {
		commitOID = resolved.HeadOID
	}

	finalBody := options.Body
	var uploadErr error
	uploaded := 0
	if len(options.Assets) > 0 {
		uploader := attachments.NewUploader(func(ctx context.Context, asset attachments.UserAsset) (string, error) {
			return client.UploadAttachment(ctx, targetPull.Repository, resolved, asset)
		})
		var result attachments.UploadResult
		finalBody, result, uploadErr = uploader.UploadAndAttach(ctx, options.Body, options.BodyDir, options.Assets)
		uploaded = result.Uploaded
		if uploadErr != nil && uploaded == 0 {
			printer(options).Failure(output.Result{Name: options.Name, Source: options.Source}, "save artifact", uploadErr)
			return ErrSilent
		}
	}

	artifact, saveErr := client.PutArtifact(ctx, targetPull.Repository, resolved, options.Name, finalBody, commitOID)
	result := output.Result{Number: artifact.Number, Name: options.Name, Source: options.Source}
	if saveErr != nil {
		if uploadErr != nil {
			saveErr = errors.Join(uploadErr, saveErr)
		}
		printer(options).Failure(result, "save artifact", saveErr)
		return ErrSilent
	}

	repoName := targetPull.Repository.Owner + "/" + targetPull.Repository.Name
	if uploadErr != nil {
		printer(options).Partial(result, repoName, resolved.Number, uploadErr)
		return ErrSilent
	}
	printer(options).Success(result, repoName, resolved.Number)
	return nil
}

func printer(options *UpsertOptions) output.Printer {
	return output.Printer{
		Out:         options.Deps.Out,
		ErrOut:      options.Deps.ErrOut,
		IsStdoutTTY: options.Deps.IsStdoutTTY,
	}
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
