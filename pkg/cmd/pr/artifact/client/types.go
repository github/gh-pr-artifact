package client

import (
	"slices"
	"time"
)

// The artifact types gh knows. The API stores a type with each artifact. A
// generic artifact is a Markdown document, and an embedded_html artifact is an
// HTML document, whose body is raw HTML.
const (
	TypeGeneric      = "generic"
	TypeEmbeddedHTML = "embedded_html"
)

// Types lists the artifact types, in the order flags list them.
var Types = []string{TypeGeneric, TypeEmbeddedHTML}

// ArtifactFields lists the --json fields of an artifact. They are the fields
// the API returns, named the way gh release names REST fields: camelCased,
// with the web URL as url.
var ArtifactFields = []string{
	"body",
	"commitOid",
	"createdAt",
	"creator",
	"id",
	"name",
	"number",
	"type",
	"updatedAt",
	"updatedByActor",
	"url",
}

// ArtifactWithVersionsFields lists the --json fields of a single artifact: the
// artifact fields, plus versions. List responses have no edit history, so only
// commands that get one artifact offer versions.
var ArtifactWithVersionsFields = append(slices.Clone(ArtifactFields), "versions")

// PullRequest is what a write needs to know about a pull request.
type PullRequest struct {
	Number int
	// RepositoryID is the base repository's REST ID, which uploads are made
	// against.
	RepositoryID int64
	// HeadOID is the pull request's head commit.
	HeadOID string
}

// Artifact is a pull request artifact as the REST API returns it. The API can
// return null for the users, commit and timestamps, so those are pointers or
// empty.
type Artifact struct {
	// ID is the API's global artifact ID. Commands address an artifact by its
	// pull request and Number instead.
	ID             int64      `json:"id"`
	Number         int        `json:"number"`
	Type           string     `json:"type"`
	Name           string     `json:"name"`
	Body           string     `json:"body"`
	CommitOID      string     `json:"commit_oid"`
	Creator        *Actor     `json:"creator"`
	UpdatedByActor *Actor     `json:"updated_by_actor"`
	CreatedAt      *time.Time `json:"created_at"`
	UpdatedAt      *time.Time `json:"updated_at"`
	// URL is the artifact's page on GitHub. The API doesn't return it, so
	// the client builds it from the pull request and artifact number.
	URL string `json:"html_url"`
}

// Actor is a user who created or updated an artifact, or saved one of its
// versions.
type Actor struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// ArtifactWithVersions is one artifact with its edit history, as the API
// returns a single artifact.
type ArtifactWithVersions struct {
	Artifact
	// Versions is the edit history as the API returns it: newest first,
	// including the current version.
	Versions []Version
}

// Version is one saved version of an artifact. The API can return null for
// the actor, commit and timestamp.
type Version struct {
	Version   int        `json:"version"`
	Name      string     `json:"name"`
	Body      string     `json:"body"`
	CommitOID string     `json:"commit_oid"`
	CreatedAt *time.Time `json:"created_at"`
	// Actor is the user who saved this version.
	Actor *Actor `json:"actor"`
}

// ExportData returns the requested fields for --json output. Fields the API
// returned as null stay null.
func (a Artifact) ExportData(fields []string) map[string]any {
	data := map[string]any{}
	for _, f := range fields {
		switch f {
		case "body":
			data[f] = a.Body
		case "commitOid":
			data[f] = nullable(a.CommitOID)
		case "createdAt":
			data[f] = a.CreatedAt
		case "creator":
			data[f] = a.Creator.export()
		case "id":
			data[f] = a.ID
		case "name":
			data[f] = a.Name
		case "number":
			data[f] = a.Number
		case "type":
			data[f] = a.Type
		case "updatedAt":
			data[f] = a.UpdatedAt
		case "updatedByActor":
			data[f] = a.UpdatedByActor.export()
		case "url":
			data[f] = a.URL
		}
	}
	return data
}

// ExportData returns the requested fields for --json output, where versions
// is the edit history, newest first. Fields the API returned as null stay
// null.
func (a ArtifactWithVersions) ExportData(fields []string) map[string]any {
	data := a.Artifact.ExportData(fields)
	if slices.Contains(fields, "versions") {
		versions := make([]map[string]any, 0, len(a.Versions))
		for _, v := range a.Versions {
			versions = append(versions, v.export())
		}
		data["versions"] = versions
	}
	return data
}

func (v Version) export() map[string]any {
	return map[string]any{
		"version":   v.Version,
		"name":      v.Name,
		"body":      v.Body,
		"commitOid": nullable(v.CommitOID),
		"createdAt": v.CreatedAt,
		"actor":     v.Actor.export(),
	}
}

func (a *Actor) export() any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"id":    a.ID,
		"login": a.Login,
	}
}

// nullable returns nil for an empty value, which the API returned as null.
func nullable(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
