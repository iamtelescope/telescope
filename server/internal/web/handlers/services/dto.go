package services

import (
	"encoding/json"

	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
)

type schemaRequest struct {
	Connection string `json:"connection"`
}

type namespacePreviewRequest struct {
	Connection string          `json:"connection"`
	Data       json.RawMessage `json:"data"`
}

func schemaInputFrom(body []byte) (servicesdomain.SchemaInput, error) {
	var req schemaRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return servicesdomain.SchemaInput{}, err
	}
	return servicesdomain.SchemaInput{
		Connection: req.Connection,
		Payload:    json.RawMessage(body),
	}, nil
}
