package client

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArtifactExportData(t *testing.T) {
	createdAt := time.Date(2026, 11, 5, 19, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 11, 6, 9, 30, 0, 0, time.UTC)
	commit := strings.Repeat("a", 40)

	full := Artifact{
		ID:             42,
		Number:         7,
		Type:           TypeGeneric,
		Name:           "visual report",
		Body:           "# Report",
		CommitOID:      commit,
		Creator:        &Actor{ID: 2, Login: "hubot"},
		UpdatedByActor: &Actor{ID: 1, Login: "monalisa"},
		CreatedAt:      &createdAt,
		UpdatedAt:      &updatedAt,
		URL:            "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7",
	}

	tests := []struct {
		name     string
		artifact Artifact
		fields   []string
		wantJSON string
	}{
		{
			name:     "every field",
			artifact: full,
			fields:   ArtifactFields,
			wantJSON: `{
				"body": "# Report",
				"commitOid": "` + commit + `",
				"createdAt": "2026-11-05T19:00:00Z",
				"creator": {"id": 2, "login": "hubot"},
				"id": 42,
				"name": "visual report",
				"number": 7,
				"type": "generic",
				"updatedAt": "2026-11-06T09:30:00Z",
				"updatedByActor": {"id": 1, "login": "monalisa"},
				"url": "https://github.com/monalisa/monas-cafe/pull/142/artifacts/7"
			}`,
		},
		{
			name:     "a null commit, users and timestamps stay null",
			artifact: Artifact{ID: 43, Number: 8, Type: TypeGeneric, Name: "test results"},
			fields:   []string{"commitOid", "creator", "updatedByActor", "createdAt", "updatedAt"},
			wantJSON: `{
				"commitOid": null,
				"createdAt": null,
				"creator": null,
				"updatedAt": null,
				"updatedByActor": null
			}`,
		},
		{
			name:     "only the requested fields",
			artifact: full,
			fields:   []string{"number", "name", "type"},
			wantJSON: `{"name": "visual report", "number": 7, "type": "generic"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.artifact.ExportData(tt.fields))
			require.NoError(t, err)
			assert.JSONEq(t, tt.wantJSON, string(got))
		})
	}
}

func TestArtifactWithVersionsExportData(t *testing.T) {
	createdAt := time.Date(2026, 11, 5, 19, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 11, 6, 9, 30, 0, 0, time.UTC)
	commit := strings.Repeat("a", 40)

	withHistory := ArtifactWithVersions{
		Artifact: Artifact{ID: 42, Number: 7, Type: TypeGeneric, Name: "visual report", Body: "# Report v2"},
		Versions: []Version{
			{Version: 2, Name: "visual report", Body: "# Report v2", CreatedAt: &updatedAt, Actor: &Actor{ID: 1, Login: "monalisa"}},
			{Version: 1, Name: "visual report", Body: "# Report", CommitOID: commit, CreatedAt: &createdAt},
		},
	}

	tests := []struct {
		name     string
		artifact ArtifactWithVersions
		fields   []string
		wantJSON string
	}{
		{
			name:     "versions newest first, with null commits and actors",
			artifact: withHistory,
			fields:   []string{"number", "versions"},
			wantJSON: `{
				"number": 7,
				"versions": [
					{"version": 2, "name": "visual report", "body": "# Report v2", "commitOid": null,
						"createdAt": "2026-11-06T09:30:00Z", "actor": {"id": 1, "login": "monalisa"}},
					{"version": 1, "name": "visual report", "body": "# Report", "commitOid": "` + commit + `",
						"createdAt": "2026-11-05T19:00:00Z", "actor": null}
				]
			}`,
		},
		{
			name:     "no edit history is an empty list",
			artifact: ArtifactWithVersions{Artifact: Artifact{Number: 8}},
			fields:   []string{"versions"},
			wantJSON: `{"versions": []}`,
		},
		{
			name:     "versions only when requested",
			artifact: withHistory,
			fields:   []string{"number", "body"},
			wantJSON: `{"number": 7, "body": "# Report v2"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.artifact.ExportData(tt.fields))
			require.NoError(t, err)
			assert.JSONEq(t, tt.wantJSON, string(got))
		})
	}
}
