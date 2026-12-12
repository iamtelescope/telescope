package rbac

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/model"
)

const (
	ReasonRole       = "role"
	ReasonTokenScope = "token_scope"
	ReasonNotVisible = "not_visible"
)

type DeniedError struct {
	base   error
	reason string
}

func (e *DeniedError) Error() string { return e.base.Error() }

func (e *DeniedError) Unwrap() error { return e.base }

func (e *DeniedError) DenialReason() string { return e.reason }

func Deny(ctx context.Context, caller model.Principal, perm string, hidden bool, permsFor func(model.Principal) ([]string, error)) error {
	if hidden {
		return &DeniedError{base: ErrHidden, reason: ReasonNotVisible}
	}
	reason := ReasonRole
	if caller.TokenScope != nil {
		owner := caller
		owner.TokenScope = nil
		held, err := permsFor(owner)
		if err != nil {
			return err
		}
		if slices.Contains(held, perm) {
			reason = ReasonTokenScope
		}
	}
	return &DeniedError{base: ErrForbidden, reason: reason}
}
