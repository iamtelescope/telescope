package client

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const errorDomain = "telescope"

type Error struct {
	Code        codes.Code
	Message     string
	Reason      telescopev1.ErrorReason
	Metadata    map[string]string
	Fields      map[string]string
	Diagnostics []*telescopev1.QueryDiagnostic
	Quota       []QuotaViolation
	RetryAfter  time.Duration

	status *status.Status
}

type QuotaViolation struct {
	Subject     string
	Description string
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("telescope: ")
	b.WriteString(e.Code.String())
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if e.Reason != telescopev1.ErrorReason_ERROR_REASON_UNSPECIFIED {
		b.WriteString(" [")
		b.WriteString(e.Reason.String())
		b.WriteString("]")
	}
	if len(e.Fields) > 0 {
		paths := make([]string, 0, len(e.Fields))
		for p := range e.Fields {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for i, p := range paths {
			if i == 0 {
				b.WriteString(": ")
			} else {
				b.WriteString("; ")
			}
			b.WriteString(p)
			b.WriteString(": ")
			b.WriteString(e.Fields[p])
		}
	}
	return b.String()
}

func (e *Error) GRPCStatus() *status.Status {
	return e.status
}

func (e *Error) Is(target error) bool {
	switch t := target.(type) {
	case *codeError:
		return t.code == e.Code
	case *reasonError:
		return t.reason == e.Reason
	case *quotaError:
		return e.Code == codes.ResourceExhausted && len(e.Quota) > 0
	}
	switch target {
	case context.DeadlineExceeded:
		return e.Code == codes.DeadlineExceeded
	case context.Canceled:
		return e.Code == codes.Canceled
	}
	return false
}

type codeError struct {
	code codes.Code
}

func (e *codeError) Error() string { return "telescope: " + e.code.String() }

type reasonError struct {
	reason telescopev1.ErrorReason
}

func (e *reasonError) Error() string { return "telescope: " + e.reason.String() }

type quotaError struct{}

func (*quotaError) Error() string { return "telescope: a guardrail refused the query" }

var (
	ErrCanceled           error = &codeError{codes.Canceled}
	ErrInvalidArgument    error = &codeError{codes.InvalidArgument}
	ErrDeadlineExceeded   error = &codeError{codes.DeadlineExceeded}
	ErrNotFound           error = &codeError{codes.NotFound}
	ErrAlreadyExists      error = &codeError{codes.AlreadyExists}
	ErrPermissionDenied   error = &codeError{codes.PermissionDenied}
	ErrResourceExhausted  error = &codeError{codes.ResourceExhausted}
	ErrFailedPrecondition error = &codeError{codes.FailedPrecondition}
	ErrAborted            error = &codeError{codes.Aborted}
	ErrUnimplemented      error = &codeError{codes.Unimplemented}
	ErrInternal           error = &codeError{codes.Internal}
	ErrUnavailable        error = &codeError{codes.Unavailable}
	ErrUnauthenticated    error = &codeError{codes.Unauthenticated}

	ErrDataSource   error = &reasonError{telescopev1.ErrorReason_DATA_SOURCE_ERROR}
	ErrEtagMismatch error = &reasonError{telescopev1.ErrorReason_ETAG_MISMATCH}

	ErrQuotaExceeded error = &quotaError{}
)

func IsReason(err error, reason telescopev1.ErrorReason) bool {
	return errors.Is(err, &reasonError{reason})
}

func convert(err error) error {
	if err == nil {
		return nil
	}
	var already *Error
	if errors.As(err, &already) {
		return err
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	return fromStatus(st)
}

func fromStatus(st *status.Status) *Error {
	e := &Error{Code: st.Code(), Message: st.Message(), status: st}
	for _, d := range st.Details() {
		switch detail := d.(type) {
		case *errdetails.ErrorInfo:
			if detail.GetDomain() != errorDomain {
				continue
			}
			if v, ok := telescopev1.ErrorReason_value[detail.GetReason()]; ok {
				e.Reason = telescopev1.ErrorReason(v)
			}
			if len(detail.GetMetadata()) > 0 {
				e.Metadata = detail.GetMetadata()
			}
		case *errdetails.QuotaFailure:
			for _, v := range detail.GetViolations() {
				e.Quota = append(e.Quota, QuotaViolation{Subject: v.GetSubject(), Description: v.GetDescription()})
			}
		case *errdetails.RetryInfo:
			e.RetryAfter = detail.GetRetryDelay().AsDuration()
		case *errdetails.BadRequest:
			for _, v := range detail.GetFieldViolations() {
				if e.Fields == nil {
					e.Fields = map[string]string{}
				}
				if prev, ok := e.Fields[v.GetField()]; ok {
					e.Fields[v.GetField()] = prev + " " + v.GetDescription()
					continue
				}
				e.Fields[v.GetField()] = v.GetDescription()
			}
		case *telescopev1.QueryDiagnostics:
			e.Diagnostics = append(e.Diagnostics, detail.GetDiagnostics()...)
		}
	}
	return e
}
