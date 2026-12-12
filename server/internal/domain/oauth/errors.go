package oauth

import "errors"

const (
	CodeInvalidRequest          = "invalid_request"
	CodeInvalidGrant            = "invalid_grant"
	CodeInvalidTarget           = "invalid_target"
	CodeInvalidScope            = "invalid_scope"
	CodeUnsupportedResponseType = "unsupported_response_type"
	CodeAccessDenied            = "access_denied"
)

var (
	ErrRequestNotFound    = errors.New("oauth: authorization request not found, already decided or expired")
	ErrConnectionNotFound = errors.New("oauth: connection not found")
	ErrForbidden          = errors.New("oauth: only a signed-in user manages connections")
)

type Error struct {
	Code        string
	Description string
}

func (e *Error) Error() string { return "oauth: " + e.Code + ": " + e.Description }

func fail(code, description string) *Error {
	return &Error{Code: code, Description: description}
}

type ClientError struct {
	Description string
}

func (e *ClientError) Error() string { return "oauth: " + e.Description }

type RedirectError struct {
	Location    string
	Code        string
	Description string
}

func (e *RedirectError) Error() string { return "oauth: " + e.Code + ": " + e.Description }
