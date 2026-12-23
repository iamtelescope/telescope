package guardrails

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/managed"
)

func label(stored string) *string {
	return &stored
}

func relabel(ctx context.Context, stored string, sent *string) (*string, error) {
	next, err := managed.Next(ctx, stored, sent)
	if err != nil {
		return nil, err
	}
	return &next, nil
}

func cleanLabel(sent *string) FieldErrors {
	if err := managed.Clean(sent); err != nil {
		return FieldErrors{managed.Field: err.Error()}
	}
	return nil
}
