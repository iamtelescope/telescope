package grpcapi

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

func violationField(t *testing.T, err error) string {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code(), "%v", err)
	require.Len(t, st.Details(), 1)
	br, ok := st.Details()[0].(*errdetails.BadRequest)
	require.True(t, ok)
	require.Len(t, br.FieldViolations, 1)
	return br.FieldViolations[0].Field
}

func firstPage(t *testing.T, r listRequest) listPlan {
	t.Helper()
	plan, err := planList(r)
	require.NoError(t, err)
	return plan
}

var keys = map[string]string{"name": "name", "create_time": "created_at"}

func TestPaging_TokenRoundTrip(t *testing.T) {
	r := listRequest{method: "ListConnections", size: 2, orderBy: "name desc", sortKeys: keys, params: []string{"prod"}}
	plan := firstPage(t, r)
	assert.Equal(t, listing.Page{Limit: 2, Offset: 0}, plan.Page)
	assert.Equal(t, listing.Sort{Key: "name", Desc: true}, plan.Sort)

	token, total := plan.next(2, 5)
	assert.Equal(t, int32(5), total)
	require.NotEmpty(t, token)

	r.token = token
	second := firstPage(t, r)
	assert.Equal(t, 2, second.Page.Offset)

	r.size = 10
	third := firstPage(t, r)
	assert.Equal(t, 2, third.Page.Offset, "page_size may change between pages")

	last, _ := third.next(3, 5)
	assert.Empty(t, last, "no token after the last page")
	none, _ := firstPage(t, listRequest{method: "ListConnections", sortKeys: keys}).next(0, 0)
	assert.Empty(t, none)
}

func TestPaging_TokenIsBoundToTheRequest(t *testing.T) {
	r := listRequest{method: "ListConnections", size: 1, orderBy: "name", sortKeys: keys, params: []string{"prod"}}
	token, _ := firstPage(t, r).next(1, 3)

	for name, changed := range map[string]listRequest{
		"query":    {method: "ListConnections", orderBy: "name", sortKeys: keys, params: []string{"dev"}},
		"order_by": {method: "ListConnections", orderBy: "name desc", sortKeys: keys, params: []string{"prod"}},
		"method":   {method: "ListSources", orderBy: "name", sortKeys: keys, params: []string{"prod"}},
		"access":   {method: "ListConnections", orderBy: "name", sortKeys: keys, params: []string{"prod", "use"}},
	} {
		t.Run(name, func(t *testing.T) {
			changed.token = token
			_, err := planList(changed)
			assert.Equal(t, "page_token", violationField(t, err))
		})
	}
}

func TestPaging_GarbageTokenIsRefused(t *testing.T) {
	for _, token := range []string{"x", "!!!", encodePageToken(pageToken{Offset: -1, Fingerprint: "f"}), "e30"} {
		_, err := planList(listRequest{method: "ListConnections", token: token, sortKeys: keys})
		assert.Equal(t, "page_token", violationField(t, err), "token %q", token)
	}
}

func TestPaging_NegativePageSize(t *testing.T) {
	_, err := planList(listRequest{method: "ListConnections", size: -1, sortKeys: keys})
	assert.Equal(t, "page_size", violationField(t, err))
}

func TestPaging_ZeroAndHugeSizesAreLeftToTheDomain(t *testing.T) {
	assert.Equal(t, 0, firstPage(t, listRequest{sortKeys: keys}).Page.Limit)
	assert.Equal(t, 5000, firstPage(t, listRequest{size: 5000, sortKeys: keys}).Page.Limit)
}

func TestParseOrderBy(t *testing.T) {
	cases := map[string]struct {
		sort listing.Sort
		bad  bool
	}{
		"":                  {},
		"name":              {sort: listing.Sort{Key: "name"}},
		"  name   desc ":    {sort: listing.Sort{Key: "name", Desc: true}},
		"create_time desc":  {sort: listing.Sort{Key: "created_at", Desc: true}},
		"name asc":          {bad: true},
		"name desc extra":   {bad: true},
		"name, create_time": {bad: true},
		"created_at":        {bad: true},
		"uid":               {bad: true},
	}
	for in, want := range cases {
		sort, msg := parseOrderBy(in, keys)
		if want.bad {
			assert.NotEmpty(t, msg, "%q must be refused", in)
			continue
		}
		assert.Empty(t, msg, "%q", in)
		assert.Equal(t, want.sort, sort, "%q", in)
	}
}
