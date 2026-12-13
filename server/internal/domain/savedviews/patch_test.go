package savedviews

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/patch"
)

func TestApplyPatch_SavedView(t *testing.T) {
	cur := UpdateInput{Scope: ScopePersonal, Name: "Errors", Shared: true, Data: Data{Query: "level = error", RawQuery: "x = 1", Limit: 100}}
	in := UpdateInput{Scope: ScopeSource, Name: "stale", Data: Data{Query: "level = warn", RawQuery: "stale", Limit: 5}}
	out := applyPatch(cur, in, patch.Of("data.query", "data.limit"))
	assert.Equal(t, ScopePersonal, out.Scope)
	assert.Equal(t, "Errors", out.Name)
	assert.True(t, out.Shared)
	assert.Equal(t, "level = warn", out.Data.Query)
	assert.Equal(t, 5, out.Data.Limit)
	assert.Equal(t, "x = 1", out.Data.RawQuery, "outside the mask: the stored value")
	assert.Equal(t, in, applyPatch(cur, in, patch.All()), "everything, as the web UI sends it")
}
