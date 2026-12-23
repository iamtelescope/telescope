package grpcapi

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/durationpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
)

const errorDomain = "telescope"

func toStatus(ctx context.Context, logger *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	if st, ok := status.FromError(err); ok && st.Code() != codes.Unknown {
		return err
	}
	logger.LogAttrs(ctx, slog.LevelError, "grpc handler failed", slog.String("error", err.Error()))
	return errInternal
}

type errorRule struct {
	match   func(error) bool
	code    codes.Code
	message string
	reason  telescopev1.ErrorReason
	errText bool
}

func is(target error) func(error) bool {
	return func(err error) bool { return errors.Is(err, target) }
}

func as[T error]() func(error) bool {
	return func(err error) bool {
		var t T
		return errors.As(err, &t)
	}
}

type errorMetadata interface {
	error
	errorMetadata() map[string]string
}

var listingFieldPaths = map[string]string{
	"limit":  "page_size",
	"offset": "page_token",
	"q":      "query",
	"sort":   "order_by",
	"access": "access",
}

type errorTable []errorRule

func (t errorTable) status(ctx context.Context, logger *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	if st, ok := status.FromError(err); ok && st.Code() != codes.Unknown {
		return err
	}
	var invalid *listing.InvalidError
	if errors.As(err, &invalid) {
		return invalidArgument(map[string]string{pathOr(listingFieldPaths, invalid.Field): invalid.Message})
	}
	if errors.Is(err, rolebinding.ErrNotFound) {
		return status.Error(codes.NotFound, "role binding not found")
	}
	if errors.Is(err, rolebinding.ErrAlreadyHeld) {
		return withReason(codes.AlreadyExists, telescopev1.ErrorReason_ALREADY_EXISTS, "the subject already holds the role", nil)
	}
	if errors.Is(err, rbacdomain.ErrAlreadyMember) {
		return withReason(codes.AlreadyExists, telescopev1.ErrorReason_ALREADY_EXISTS, "a member is already in the group", nil)
	}
	if errors.Is(err, rolebinding.ErrRevisionMismatch) {
		return withReason(codes.Aborted, telescopev1.ErrorReason_REVISION_MISMATCH, "the list changed after it was read; read it again and repeat the change", nil)
	}
	var losesAccess *rolebinding.LosesAccessError
	if errors.As(err, &losesAccess) {
		return withReason(codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS, losesAccess.Error(), nil)
	}
	if errors.Is(err, rbacdomain.ErrOIDCManagedGroup) {
		return withReason(codes.FailedPrecondition, telescopev1.ErrorReason_OIDC_MANAGED_GROUP, "the group_mapping of an OIDC provider sets who of its users is in this group", nil)
	}
	var elsewhere *managed.ElsewhereError
	if errors.As(err, &elsewhere) {
		return withReason(codes.FailedPrecondition, telescopev1.ErrorReason_MANAGED_ELSEWHERE, elsewhere.Error(), map[string]string{"manager": elsewhere.By})
	}
	if errors.Is(err, conditional.ErrEtagMismatch) {
		return withReason(codes.Aborted, telescopev1.ErrorReason_ETAG_MISMATCH, "the object changed after it was read; read it again and repeat the change", nil)
	}
	var quota *guardrails.QuotaError
	if errors.As(err, &quota) {
		return quotaExceeded(quota)
	}
	var timeout *guardrails.TimeoutError
	if errors.As(err, &timeout) {
		return status.Error(codes.DeadlineExceeded, timeout.Error())
	}
	var notCovered *rbac.NotCoveredError
	if errors.As(err, &notCovered) {
		return withReason(codes.PermissionDenied, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS, notCovered.Error(), map[string]string{
			"role":                notCovered.Role,
			"missing_permissions": strings.Join(notCovered.Missing, ","),
		})
	}
	var bindingsNotCovered *rbac.BindingsNotCoveredError
	if errors.As(err, &bindingsNotCovered) {
		return withReason(codes.PermissionDenied, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS, bindingsNotCovered.Error(), nil)
	}
	var roleNotCovered *rbac.RoleChangeNotCoveredError
	if errors.As(err, &roleNotCovered) {
		return withReason(codes.PermissionDenied, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS, roleNotCovered.Error(), map[string]string{
			"role":                roleNotCovered.Role,
			"missing_permissions": strings.Join(roleNotCovered.Missing, ","),
		})
	}
	for _, rule := range t {
		if !rule.match(err) {
			continue
		}
		message := rule.message
		if rule.errText {
			message = err.Error()
		}
		if rule.reason == telescopev1.ErrorReason_ERROR_REASON_UNSPECIFIED {
			return status.Error(rule.code, message)
		}
		var metadata map[string]string
		var withMeta errorMetadata
		if errors.As(err, &withMeta) {
			metadata = withMeta.errorMetadata()
		}
		return withReason(rule.code, rule.reason, message, metadata)
	}
	return toStatus(ctx, logger, err)
}

func pathOr(paths map[string]string, key string) string {
	if p, ok := paths[key]; ok {
		return p
	}
	return key
}

func fieldViolations(fieldErrs map[string]string, path func(string) string, more ...protoadapt.MessageV1) error {
	out := make(map[string]string, len(fieldErrs))
	for key, msg := range fieldErrs {
		p := path(key)
		out[p] = joinMessage(out[p], msg)
	}
	return invalidArgumentWith(out, more...)
}

func takenViolations(fieldErrs map[string]string, path func(string) string, key, taken string) error {
	if fieldErrs[key] != taken {
		return fieldViolations(fieldErrs, path)
	}
	return fieldViolations(fieldErrs, path, &errdetails.ErrorInfo{Reason: telescopev1.ErrorReason_ALREADY_EXISTS.String(), Domain: errorDomain})
}

func invalidArgument(fieldErrs map[string]string) error {
	return invalidArgumentWith(fieldErrs)
}

func invalidArgumentWith(fieldErrs map[string]string, more ...protoadapt.MessageV1) error {
	fields := make([]string, 0, len(fieldErrs))
	for f := range fieldErrs {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	violations := make([]*errdetails.BadRequest_FieldViolation, 0, len(fields))
	for _, f := range fields {
		violations = append(violations, &errdetails.BadRequest_FieldViolation{Field: f, Description: fieldErrs[f]})
	}
	st, err := status.New(codes.InvalidArgument, "invalid request").WithDetails(append([]protoadapt.MessageV1{&errdetails.BadRequest{FieldViolations: violations}}, more...)...)
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid request")
	}
	return st.Err()
}

func quotaSubject(e *guardrails.QuotaError) string {
	if e.Resource.Kind != guardrails.ResourceSystem {
		return string(e.Resource.Kind) + "/" + e.Resource.Name
	}
	if e.Counter == guardrails.CounterMCPRatePerUser {
		return "system/" + string(guardrails.SystemOperationMCP)
	}
	return "system/" + string(guardrails.SystemOperationAPI)
}

func quotaExceeded(e *guardrails.QuotaError) error {
	details := []protoadapt.MessageV1{&errdetails.QuotaFailure{Violations: []*errdetails.QuotaFailure_Violation{{
		Subject:     quotaSubject(e),
		Description: e.Description(),
	}}}}
	if e.RetryAfter > 0 {
		details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(e.RetryAfter)})
	}
	st, err := status.New(codes.ResourceExhausted, e.Error()).WithDetails(details...)
	if err != nil {
		return status.Error(codes.ResourceExhausted, e.Error())
	}
	return st.Err()
}

func withReason(code codes.Code, reason telescopev1.ErrorReason, message string, metadata map[string]string) error {
	st, err := status.New(code, message).WithDetails(&errdetails.ErrorInfo{
		Reason:   reason.String(),
		Domain:   errorDomain,
		Metadata: metadata,
	})
	if err != nil {
		return status.Error(code, message)
	}
	return st.Err()
}
