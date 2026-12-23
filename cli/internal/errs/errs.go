package errs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/output"
)

const (
	ExitOK           = 0
	ExitError        = 1
	ExitUsage        = 2
	ExitDifferent    = 3
	ExitLogin        = 4
	ExitConfirmation = 5
)

const (
	CodeUsage                = "usage"
	CodeLoginRequired        = "login_required"
	CodeConfirmationRequired = "confirmation_required"
	CodeConfig               = "config"
	CodeCanceled             = "canceled"
	CodeInternal             = "internal"
	CodeServerTooOld         = "server_too_old"
	CodeKeychain             = "keychain_unavailable"
	CodeSignInFailed         = "sign_in_failed"
)

type Error struct {
	Body   output.Error
	Exit   int
	Next   [][]string
	Silent bool
}

func Status(exit int) *Error {
	return &Error{Body: output.Error{Code: "exit_status", Message: fmt.Sprintf("exit status %d", exit)}, Exit: exit, Silent: true}
}

func (e *Error) Error() string { return e.Body.Message }

func New(code, message string, exit int) *Error {
	return &Error{Body: output.Error{Code: code, Message: message, Hint: localHints[code]}, Exit: exit}
}

func Usage(message string) *Error {
	return New(CodeUsage, message, ExitUsage)
}

func (e *Error) WithHint(hint string) *Error {
	e.Body.Hint = hint
	return e
}

func (e *Error) WithNext(next ...[]string) *Error {
	e.Next = append(e.Next, next...)
	return e
}

var localHints = map[string]string{
	CodeLoginRequired:        "Sign in with telescopectl login, or set TELESCOPE_TOKEN to an API key.",
	CodeConfirmationRequired: "Run the command again with --yes once a person has agreed to it.",
	CodeConfig:               "Check the file named in the message, or run telescopectl config path.",
	CodeServerTooOld:         "Update the Telescope server, or use a telescopectl of the server's version.",
	CodeKeychain:             "Unlock or set up the system keychain, or sign in with --insecure-storage to keep the sign-in in a file only you can read.",
	CodeSignInFailed:         "Check the --server address and try again; the message says what the server or the browser answered.",
}

var ReasonHints = map[telescopev1.ErrorReason]string{
	telescopev1.ErrorReason_CONNECTION_IN_USE:      "Delete the sources of the connection first, or move them to another connection.",
	telescopev1.ErrorReason_SECRETS_UNAVAILABLE:    "Send the secrets of the connection again: the server cannot decrypt the stored ones.",
	telescopev1.ErrorReason_CONNECTION_TEST_FAILED: "Check the address, the port and the credentials; the message has the data source's error.",
	telescopev1.ErrorReason_ROLE_CYCLE:             "Remove one of the roles or group memberships named in the message.",
	telescopev1.ErrorReason_CANNOT_ACT_ON_SELF:     "Ask another administrator to do it.",
	telescopev1.ErrorReason_NOT_LOCAL_USER:         "The user signs in through GitHub or OIDC; there is no local password to reset.",
	telescopev1.ErrorReason_ACCOUNT_DISABLED:       "Activate the service account first.",
	telescopev1.ErrorReason_DATA_SOURCE_ERROR:      "The data source failed the query. Retry only if the cause passes, such as a load peak.",
	telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS:  "You can grant only what you hold yourself; ask someone who holds the missing permissions.",
	telescopev1.ErrorReason_BUILTIN_ROLE:           "Built-in roles cannot change; create a custom role instead.",
	telescopev1.ErrorReason_ETAG_MISMATCH:          "The object changed after you read it. Read it again and repeat the change.",
	telescopev1.ErrorReason_ALREADY_EXISTS:         "It is already there. Read it, or change the one that exists.",
	telescopev1.ErrorReason_REVISION_MISMATCH:      "The list changed after you read it. Read it again and repeat the change.",
	telescopev1.ErrorReason_LOSES_ACCESS:           "Keep a binding that lets you change the list, or have somebody else make this change.",
	telescopev1.ErrorReason_MANAGED_ELSEWHERE:      "Another tool, such as Terraform, manages the object: change it there, or confirm the change here with --ignore-manager.",
	telescopev1.ErrorReason_OIDC_MANAGED_GROUP:     "The OIDC provider sets which of its users are in this group at every sign-in; change them at the provider.",
}

var codeHints = map[codes.Code]string{
	codes.Unauthenticated:    "Sign in again with telescopectl login, or check TELESCOPE_TOKEN.",
	codes.PermissionDenied:   "Your roles do not allow this. Ask an administrator for a role that does.",
	codes.NotFound:           "Check the name; a list command shows what exists and what you can see.",
	codes.InvalidArgument:    "Fix the fields named in the error.",
	codes.Unavailable:        "The server could not be reached or is restarting. Try again.",
	codes.DeadlineExceeded:   "The call ran out of time. Narrow the request or try again.",
	codes.Unimplemented:      "The server does not know this call. Update the server, or use a telescopectl of its version.",
	codes.ResourceExhausted:  "A limit was reached. Wait, or narrow the request.",
	codes.AlreadyExists:      "Choose another name, or update the existing object.",
	codes.FailedPrecondition: "The object is not in a state that allows this; the message says why.",
}

func From(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var jqErr *output.JQError
	if errors.As(err, &jqErr) {
		return Usage(jqErr.Error())
	}
	if errors.Is(err, context.Canceled) {
		return New(CodeCanceled, "Canceled.", ExitError)
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		return fromClient(ce)
	}
	return New(CodeInternal, err.Error(), ExitError)
}

func fromClient(ce *client.Error) *Error {
	out := &Error{Exit: ExitError}
	out.Body.Code = codeName(ce)
	out.Body.Message = ce.Message
	if out.Body.Message == "" {
		out.Body.Message = ce.Code.String()
	}
	out.Body.Fields = ce.Fields
	if len(ce.Diagnostics) > 0 {
		diags := make([]any, 0, len(ce.Diagnostics))
		for _, d := range ce.Diagnostics {
			raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(d)
			if err != nil {
				continue
			}
			g, err := output.Generic(jsonRaw(raw))
			if err == nil {
				diags = append(diags, g)
			}
		}
		out.Body.Diagnostics = diags
	}
	if len(ce.Quota) > 0 {
		q := make([]map[string]string, len(ce.Quota))
		for i, v := range ce.Quota {
			q[i] = map[string]string{"subject": v.Subject, "description": v.Description}
		}
		out.Body.Quota = q
	}
	if ce.RetryAfter > 0 {
		out.Body.RetryAfter = ce.RetryAfter.String()
	}
	out.Body.Retryable = retryable(ce)
	if h, ok := ReasonHints[ce.Reason]; ok {
		out.Body.Hint = h
	} else {
		out.Body.Hint = codeHints[ce.Code]
	}
	if ce.Code == codes.Unauthenticated {
		out.Exit = ExitLogin
		out.Next = [][]string{{"telescopectl", "login"}}
	}
	return out
}

func codeName(ce *client.Error) string {
	if ce.Reason != telescopev1.ErrorReason_ERROR_REASON_UNSPECIFIED {
		return strings.ToLower(ce.Reason.String())
	}
	return CodeOf(ce.Code)
}

func CodeOf(c codes.Code) string {
	if c == codes.Canceled {
		return CodeCanceled
	}
	var b strings.Builder
	for i, r := range c.String() {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func retryable(ce *client.Error) bool {
	switch ce.Code {
	case codes.Unavailable:
		return ce.Reason != telescopev1.ErrorReason_DATA_SOURCE_ERROR
	case codes.ResourceExhausted:
		return len(ce.Quota) > 0
	}
	return false
}

type jsonRaw []byte

func (r jsonRaw) MarshalJSON() ([]byte, error) { return r, nil }
