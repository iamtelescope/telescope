package guardrails

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/model"
)

func TestAcquire_RefusesAReversedWindowBeforeTheStore(t *testing.T) {
	svc := &service{}
	_, err := svc.Acquire(context.Background(), model.Principal{ID: 1}, SourceRef{ID: 1, ConnectionID: 1}, Operation("logs"), -time.Hour)
	assert.ErrorIs(t, err, ErrReversedWindow)
	assert.EqualError(t, err, "The start must be before the end.")
}

func TestAcquireStream_RefusesAReversedWindowBeforeTheStore(t *testing.T) {
	svc := &service{}
	_, err := svc.AcquireStream(context.Background(), model.Principal{ID: 1}, SourceRef{ID: 1, ConnectionID: 1}, -time.Minute)
	assert.ErrorIs(t, err, ErrReversedWindow)
}
