package audit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

func TestPrivacy_ClientIP(t *testing.T) {
	full := Privacy{ClientIP: config.ClientIPFull}
	masked := Privacy{ClientIP: config.ClientIPMasked}
	none := Privacy{ClientIP: config.ClientIPNone}

	assert.Equal(t, "203.0.113.42", full.IP("203.0.113.42"))
	assert.Equal(t, "203.0.113.0", masked.IP("203.0.113.42"))
	assert.Equal(t, "2001:db8:1::", masked.IP("2001:db8:1:2:3:4:5:6"))
	assert.Equal(t, "203.0.113.0", masked.IP("::ffff:203.0.113.42"), "a mapped IPv4 is masked as IPv4")
	assert.Equal(t, "", none.IP("203.0.113.42"))
	assert.Equal(t, "", full.IP("not-an-ip"))
	assert.Equal(t, "", full.IP(""))
}

func TestPrivacy_UserAgent(t *testing.T) {
	on := Privacy{UserAgent: true}
	assert.Equal(t, "curl/8", on.Agent("curl/8"))
	assert.Equal(t, "", Privacy{}.Agent("curl/8"))

	long := strings.Repeat("я", 200)
	cut := on.Agent(long)
	assert.LessOrEqual(t, len(cut), maxUserAgent)
	assert.True(t, strings.HasPrefix(long, cut), "cut on a rune boundary")
}

func TestActorFrom(t *testing.T) {
	assert.Equal(t, ActorSystem, ActorFrom(model.Principal{}).Kind)

	user := ActorFrom(model.Principal{ID: 7, Username: "alice", Kind: "user", Method: common.AuthMethodSession})
	assert.Equal(t, ActorUser, user.Kind)
	assert.Nil(t, user.TokenID, "a session has no token")

	bot := ActorFrom(model.Principal{ID: 9, Username: "mcp", Kind: "service_account", Method: common.AuthMethodAPIToken,
		TokenID: 3, TokenSlug: "prod", TokenPrefix: "tlsc_ab12"})
	assert.Equal(t, ActorServiceAccount, bot.Kind)
	require.NotNil(t, bot.TokenID)
	assert.Equal(t, int64(3), *bot.TokenID)
	assert.Equal(t, "prod", bot.TokenSlug)
	assert.Equal(t, "tlsc_ab12", bot.TokenPrefix)
}

func TestFilter(t *testing.T) {
	where, err := Filter.Where(`action = 'source.delete' and via = 'mcp'`)
	require.NoError(t, err)
	assert.Contains(t, where, "action")
	assert.Contains(t, where, "'source.delete'")

	where, err = Filter.Where(`changes.timeout_ms.new > 60000`)
	require.NoError(t, err)
	assert.Contains(t, where, "changes")

	where, err = Filter.Where(`create_time > '2026-01-01T00:00:00Z' and ip = '10.0.0.1'`)
	require.NoError(t, err)
	assert.Contains(t, where, "time")
	assert.Contains(t, where, "host(ip)")

	for _, expr := range []string{`no_such_column = 1`, `token_id = 3`, `time > '2026-01-01T00:00:00Z'`, `action = `} {
		_, err = Filter.Where(expr)
		assert.Error(t, err, expr)
	}
	_, err = Filter.Where(`ip = '10.0.0.1'`, ClientFields...)
	assert.ErrorContains(t, err, `unknown field "ip"`, "a hidden field is no field at all")
	_, err = Filter.Where(`action = 'x' or user_agent ~ 'curl'`, ClientFields...)
	assert.ErrorContains(t, err, `unknown field "user_agent"`)
}

func TestCatalog(t *testing.T) {
	assert.True(t, Known(SourceUpdate))
	assert.False(t, Known("source.explode"))
	assert.Equal(t, CategoryChange, categoryOf(SourceUpdate, OutcomeOK, false))
	assert.Equal(t, CategoryActivity, categoryOf(SourceUpdate, OutcomeDenied, false), "a refusal is activity")
	assert.Equal(t, CategoryActivity, categoryOf(UserLogin, OutcomeOK, false))
	assert.Equal(t, CategoryMaintenance, categoryOf(AuditCleanup, OutcomeOK, false))
	assert.Equal(t, CategoryChange, categoryOf(UserPasswordSet, OutcomeOK, false), "a change by the system is still a change")
	assert.Equal(t, CategoryActivity, categoryOf(ConnectionRetarget, OutcomeOK, true), "an event can say it changed nothing")
}
