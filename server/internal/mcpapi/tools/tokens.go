package tools

import (
	"context"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/mcpapi"
)

var tokenErrors = []mcpapi.ErrorRule{
	{Match: mcpapi.Is(tokensdomain.ErrNotFound), Message: "This token is already revoked."},
	{Match: mcpapi.Is(oauthdomain.ErrConnectionNotFound), Message: "This connection is already revoked."},
}

type revokedOut struct {
	Revoked string `json:"revoked"`
}

func (d Deps) tokenTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "revoke_current_token",
			Title: "Revoke this connection",
			Description: "Revokes the token this connection uses, and nothing else. It cannot be undone: every later call " +
				"fails until a person connects again. Call it only when the user asks to disconnect or the work is done and " +
				"the user asked for the access to be removed after it.",
			Destructive: true,
			Idempotent:  true,
			Needs:       needsNothing,
			Visible:     everyone,
			Errors:      tokenErrors,
		}, func(ctx context.Context, caller model.Principal, _ struct{}) (string, error) {
			var err error
			switch {
			case caller.Method != common.AuthMethodOAuth:
				err = d.Tokens.RevokeCurrent(ctx, caller)
			case d.OAuth != nil:
				err = d.OAuth.RevokeCurrent(ctx, caller)
			default:
				err = oauthdomain.ErrConnectionNotFound
			}
			if err != nil {
				return "", err
			}
			return asJSON(revokedOut{Revoked: caller.TokenSlug})
		}),
	}
}
