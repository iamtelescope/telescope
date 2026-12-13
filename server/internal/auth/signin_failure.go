package auth

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/response"
)

type SignInFailure struct {
	Code    string
	Message string
}

const (
	startAgain = " Start the sign-in again."
	tryLater   = " Try again in a minute."
)

var (
	FailInternal            = SignInFailure{"internal_error", "Something went wrong on the Telescope side." + tryLater}
	FailProviderUnreachable = SignInFailure{"provider_unreachable", "Telescope could not reach the sign-in service." + tryLater}
	FailProviderDenied      = SignInFailure{"provider_denied", "The sign-in service did not let you in."}
	FailBadCallback         = SignInFailure{"bad_callback", "The answer of the sign-in service was not complete." + startAgain}
	FailStateMissing        = SignInFailure{"state_cookie_missing", "The sign-in took too long, or this page was opened a second time." + startAgain}
	FailNonceMissing        = SignInFailure{"nonce_cookie_missing", FailStateMissing.Message}
	FailVerifierMissing     = SignInFailure{"verifier_cookie_missing", FailStateMissing.Message}
	FailStateMismatch       = SignInFailure{"state_mismatch", "This sign-in was not started in this browser window." + startAgain}
	FailTokenExchange       = SignInFailure{"token_exchange_failed", "The sign-in service did not complete the sign-in." + tryLater}
	FailNoIDToken           = SignInFailure{"id_token_missing", "The sign-in service sent an answer that Telescope cannot use."}
	FailTokenRejected       = SignInFailure{"id_token_rejected", "Telescope could not verify the answer of the sign-in service." + startAgain}
	FailNonceMismatch       = SignInFailure{"nonce_mismatch", FailTokenRejected.Message}
	FailTokenMalformed      = SignInFailure{"id_token_malformed", FailNoIDToken.Message}
	FailNoSubject           = SignInFailure{"id_token_no_subject", FailNoIDToken.Message}
	FailProfile             = SignInFailure{"profile_fetch_failed", "Telescope could not read your profile from the sign-in service." + tryLater}
	FailNotAllowed          = SignInFailure{"required_claims_not_met", "This account is not allowed to sign in to Telescope. Ask your administrator for access."}
	FailNotOrgMember        = SignInFailure{"not_org_member", "This account is not in an organization that may sign in to Telescope. Ask your administrator for access."}
	FailOrgCheck            = SignInFailure{"org_check_failed", "Telescope could not check your organizations at the sign-in service." + tryLater}
	FailInactive            = SignInFailure{"account_inactive", "This account is turned off. Ask your administrator to turn it on."}
)

type ErrorRenderer func(c *gin.Context, status int, provider string, failure SignInFailure)

func FailSignIn(c *gin.Context, render ErrorRenderer, provider string, status int, failure SignInFailure) {
	if render == nil {
		c.AbortWithStatusJSON(status, response.New().MarkFailedMessage(failure.Message))
		return
	}
	render(c, status, provider, failure)
	c.Abort()
}

func (h *Handler) RenderProviderError(c *gin.Context, status int, provider string, failure SignInFailure) {
	lines := []string{
		"code: " + failure.Code,
		"provider: " + provider,
		fmt.Sprintf("status: %d", status),
		"time: " + time.Now().UTC().Format(time.RFC3339),
	}
	if id := common.RequestIDFrom(c.Request.Context()); id != "" {
		lines = append(lines, "request: "+id)
	}
	h.renderLogin(c, status, loginPageData{
		Error:                 failure.Message,
		ErrorDetails:          strings.Join(lines, "\n"),
		suppressForceProvider: true,
	})
}
