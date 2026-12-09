package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cli/go-gh/v2/pkg/jq"
	"github.com/cli/go-gh/v2/pkg/jsonpretty"
	"github.com/cli/go-gh/v2/pkg/template"
	"github.com/github/gh-pr-artifact/internal/api"
)

// ArtifactFields lists the --json fields of an artifact.
var ArtifactFields = []string{"body", "commitOid", "createdAt", "creator", "id", "name", "number", "type", "updatedAt", "updatedByActor", "url"}

// ArtifactWithVersionsFields adds the retained versions, which only a single
// artifact lookup returns.
var ArtifactWithVersionsFields = append(slices.Clone(ArtifactFields), "versions")

// JSONOptions selects fields and optional gh-compatible output formatting.
type JSONOptions struct {
	Fields      []string
	Filter      string
	Template    string
	Available   []string
	filterSet   bool
	templateSet bool
}

// Validate checks output flags before requesting data.
func (o *JSONOptions) Validate(jsonSet, filterSet, templateSet bool) error {
	o.filterSet, o.templateSet = filterSet, templateSet
	available := o.available()
	if !jsonSet && (filterSet || templateSet) {
		return errors.New("`--jq` and `--template` require `--json`")
	}
	if filterSet && templateSet {
		return errors.New("specify only one of `--jq` or `--template`")
	}
	if jsonSet && len(o.Fields) == 0 {
		return fmt.Errorf("specify JSON fields: %s", strings.Join(available, ", "))
	}
	for _, field := range o.Fields {
		if !slices.Contains(available, field) {
			return fmt.Errorf("unknown JSON field %q; available fields: %s", field, strings.Join(available, ", "))
		}
	}
	return nil
}

func (o JSONOptions) available() []string {
	if len(o.Available) > 0 {
		return o.Available
	}
	return ArtifactFields
}

// WriteList renders selected fields of each artifact as an array.
func (o JSONOptions) WriteList(p Printer, artifacts []api.Artifact) error {
	data := make([]map[string]any, 0, len(artifacts))
	for _, artifact := range artifacts {
		data = append(data, exportArtifact(artifact, o.Fields))
	}
	return o.write(p, data)
}

// WriteArtifact renders selected fields of one artifact as an object.
func (o JSONOptions) WriteArtifact(p Printer, artifact api.ArtifactWithVersions) error {
	data := exportArtifact(artifact.Artifact, o.Fields)
	if slices.Contains(o.Fields, "versions") {
		versions := make([]map[string]any, 0, len(artifact.Versions))
		for _, version := range artifact.Versions {
			versions = append(versions, map[string]any{
				"version": version.Version, "name": version.Name, "body": version.Body,
				"commitOid": nullable(version.CommitOID), "actor": version.Actor, "createdAt": version.CreatedAt,
			})
		}
		data["versions"] = versions
	}
	return o.write(p, data)
}

func exportArtifact(artifact api.Artifact, fields []string) map[string]any {
	all := map[string]any{
		"id": artifact.ID, "number": artifact.Number, "name": artifact.Name, "type": artifact.Type,
		"body": artifact.Body, "commitOid": nullable(artifact.CommitOID),
		"creator": artifact.Creator, "updatedByActor": artifact.UpdatedByActor,
		"createdAt": artifact.CreatedAt, "updatedAt": artifact.UpdatedAt, "url": artifact.URL,
	}
	selected := make(map[string]any, len(fields))
	for _, field := range fields {
		if value, ok := all[field]; ok {
			selected[field] = value
		}
	}
	return selected
}

func nullable(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (o JSONOptions) write(p Printer, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	reader := bytes.NewReader(encoded)
	if o.filterSet {
		return jq.Evaluate(reader, p.Out, o.Filter)
	}
	if o.templateSet {
		width, err := p.width()
		if err != nil {
			return err
		}
		t := template.New(p.Out, width, false)
		if err := t.Parse(o.Template); err != nil {
			return err
		}
		if err := t.Execute(reader); err != nil {
			return err
		}
		return t.Flush()
	}
	if p.isTTY() {
		return jsonpretty.Format(p.Out, reader, "  ", false)
	}
	_, err = fmt.Fprintln(p.Out, string(encoded))
	return err
}
