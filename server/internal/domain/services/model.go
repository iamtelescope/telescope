package services

import (
	"encoding/json"

	"github.com/iamtelescope/telescope/internal/domain/connections"
)

type ConnectionOverrides struct {
	Data    connections.Data
	Secrets connections.SecretInput
}

type ContextTarget struct {
	Connection string
	Kind       string
	Overrides  ConnectionOverrides
}

type NamespacePreviewInput struct {
	Connection string
	Data       json.RawMessage
}

type SchemaInput struct {
	Connection string
	Payload    json.RawMessage
}

type BrowseInput struct {
	Connection string
	Catalog    string
	Database   string
	Table      string
}
