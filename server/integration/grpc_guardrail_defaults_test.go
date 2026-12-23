package integration

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestGRPCGuardrails_TheDefaultsAreWhatANewObjectGets(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := grpcClients{
		conns:   telescopev1.NewConnectionServiceClient(g.Conn),
		sources: telescopev1.NewSourceServiceClient(g.Conn),
	}
	limits := telescopev1.NewGuardrailServiceClient(g.Conn)
	_, owner := grpcManager(t, s)
	_, nobody := grpcNobody(t, s)

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, owner, connSlug)
	dropSource(t, c, owner, srcSlug)
	_, err := c.conns.CreateConnection(owner, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(owner, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	for kind, slug := range map[telescopev1.ResourceKind]string{
		telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION: connSlug,
		telescopev1.ResourceKind_RESOURCE_KIND_SOURCE:     srcSlug,
	} {
		defaults, err := limits.GetDefaultGuardrails(nobody, &telescopev1.GetDefaultGuardrailsRequest{Kind: kind})
		require.NoError(t, err, "any caller may ask")
		assert.Equal(t, kind, defaults.GetResource().GetKind())
		assert.Empty(t, defaults.GetResource().GetName())
		assert.Empty(t, defaults.GetEtag())
		assert.Nil(t, defaults.GetUpdateTime())

		actual, err := limits.GetGuardrails(owner, &telescopev1.GetGuardrailsRequest{Resource: &telescopev1.Resource{Kind: kind, Name: slug}})
		require.NoError(t, err)
		actual.Resource.Name = ""
		actual.Etag = ""
		actual.UpdateTime = nil
		assert.True(t, proto.Equal(defaults, actual), "%s: defaults %v, a new one %v", kind, defaults, actual)
	}

	_, err = limits.GetDefaultGuardrails(nobody, &telescopev1.GetDefaultGuardrailsRequest{})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}
