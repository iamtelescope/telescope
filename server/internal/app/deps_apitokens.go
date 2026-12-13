package app

import (
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/store"
	tokenshandler "github.com/iamtelescope/telescope/internal/web/handlers/apitokens"
	sahandler "github.com/iamtelescope/telescope/internal/web/handlers/serviceaccounts"
)

func buildAPITokensHandlers(s store.Store, rec *audit.Recorder) (*tokenshandler.Handler, *sahandler.Handler, tokensdomain.Service, sadomain.Service) {
	tokens := tokensdomain.NewService(s, rec)
	sa := sadomain.NewService(s, tokens, rec)
	return tokenshandler.NewHandler(tokens), sahandler.NewHandler(sa), tokens, sa
}
