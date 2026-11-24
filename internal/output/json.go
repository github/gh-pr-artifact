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

var artifactFields = []string{"body", "commitOid", "createdAt", "creator", "id", "name", "number", "type", "updatedAt"}

// JSONOptions selects fields and optional gh-compatible output formatting.
type JSONOptions struct {
	Fields      []string
	Filter      string
	Template    string
	filterSet   bool
	templateSet bool
}

// Validate checks output flags before requesting data.
func (o *JSONOptions) Validate(jsonSet, filterSet, templateSet bool) error {
	o.filterSet, o.templateSet = filterSet, templateSet
	if !jsonSet && (filterSet || templateSet) {
		return errors.New("`--jq` and `--template` require `--json`")
	}
	if filterSet && templateSet {
		return errors.New("specify only one of `--jq` or `--template`")
	}
	if jsonSet && len(o.Fields) == 0 {
		return fmt.Errorf("specify JSON fields: %s", strings.Join(artifactFields, ", "))
	}
	for _, field := range o.Fields {
		if !slices.Contains(artifactFields, field) {
			return fmt.Errorf("unknown JSON field %q; available fields: %s", field, strings.Join(artifactFields, ", "))
		}
	}
	return nil
}

// Write renders selected fields as an object for view or an array for list.
func (o JSONOptions) Write(p Printer, artifacts []api.Artifact, single bool) error {
	data := make([]map[string]any, 0, len(artifacts))
	for _, artifact := range artifacts {
		var commit *string
		if artifact.CommitOID != "" {
			value := artifact.CommitOID
			commit = &value
		}
		all := map[string]any{
			"id": artifact.ID, "number": artifact.Number, "name": artifact.Name,
			"body": artifact.Body, "commitOid": commit, "creator": artifact.Creator, "type": artifact.Type,
			"createdAt": artifact.CreatedAt, "updatedAt": artifact.UpdatedAt,
		}
		selected := make(map[string]any, len(o.Fields))
		for _, field := range o.Fields {
			selected[field] = all[field]
		}
		data = append(data, selected)
	}
	var value any = data
	if single {
		if len(data) != 1 {
			return errors.New("expected exactly one artifact for JSON view")
		}
		value = data[0]
	}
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
