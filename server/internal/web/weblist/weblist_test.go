package weblist

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

func ctxFor(query string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/x?"+query, nil)
	return c
}

func TestParse(t *testing.T) {
	p, err := Parse(ctxFor("limit=20&offset=40&q=prod&sort=slug&order=desc"))
	require.NoError(t, err)
	assert.Equal(t, Params{
		Search: "prod",
		Sort:   listing.Sort{Key: "slug", Desc: true},
		Page:   listing.Page{Limit: 20, Offset: 40},
	}, p)
}

func TestParse_Defaults(t *testing.T) {
	p, err := Parse(ctxFor(""))
	require.NoError(t, err)
	assert.Equal(t, Params{}, p)
}

func TestParse_Rejects(t *testing.T) {
	for _, q := range []string{"limit=abc", "offset=1.5", "order=sideways"} {
		_, err := Parse(ctxFor(q))
		var inv *listing.InvalidError
		require.True(t, errors.As(err, &inv), q)
	}
}
