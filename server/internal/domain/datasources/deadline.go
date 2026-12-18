package datasources

import (
	"context"
	"time"
)

type Operation string

const (
	OperationLogs         Operation = "logs"
	OperationHistogram    Operation = "histogram"
	OperationAutocomplete Operation = "autocomplete"
	OperationJSONKeys     Operation = "json_keys"
	OperationScope        Operation = "scope"
	OperationFacets       Operation = "facets"
)

type LocalOperations interface {
	Local(op Operation) bool
}

func IsLocal(ds DataSource, op Operation) bool {
	local, ok := ds.(LocalOperations)
	return ok && local.Local(op)
}

func SecondsLeft(ctx context.Context) (int, bool) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, false
	}
	left := time.Until(deadline)
	secs := int((left + time.Second - 1) / time.Second)
	return max(secs, 1), true
}

type sourceTimeout struct{ err error }

func (e *sourceTimeout) Error() string { return e.err.Error() }

func (e *sourceTimeout) Unwrap() []error { return []error{e.err, context.DeadlineExceeded} }

func SourceTimedOut(err error) error {
	if err == nil {
		return nil
	}
	return &sourceTimeout{err: err}
}
