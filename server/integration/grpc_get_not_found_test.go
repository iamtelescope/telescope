package integration

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/testutil"
)

var getsWithoutAnObject = map[string]string{
	"telescope.v1.IdentityService/GetVersion":                       "the server itself",
	"telescope.v1.GuardrailService/GetSystemGuardrails":             "always there",
	"telescope.v1.GuardrailService/GetSystemQuota":                  "the caller's own",
	"telescope.v1.GuardrailService/GetDefaultGuardrails":            "a constant per kind",
	"telescope.v1.SystemSettingsService/GetSystemSettings":          "always there",
	"telescope.v1.AuditService/GetAuditFilterSchema":                "a constant",
	"telescope.v1.ServiceAccountService/GetOrphanedServiceAccounts": "a question about a change, not an object",
}

func TestGRPC_AGetOfNothingIsNotFound(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	_, admin := grpcAdmin(t, s)
	missing := testutil.UniqueSlug(t, "gone")

	for service := range g.Server.ServiceInfo() {
		if !strings.HasPrefix(service, "telescope.v1.") {
			continue
		}
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service))
		require.NoError(t, err)
		methods := desc.(protoreflect.ServiceDescriptor).Methods()
		for i := range methods.Len() {
			m := methods.Get(i)
			name := service + "/" + string(m.Name())
			if !strings.HasPrefix(string(m.Name()), "Get") {
				continue
			}
			if _, ok := getsWithoutAnObject[name]; ok {
				continue
			}
			req := dynamicpb.NewMessage(m.Input())
			addressed(req, missing)
			if fd := req.Descriptor().Fields().ByName("kind"); fd != nil && fd.Kind() == protoreflect.EnumKind && fd.Enum().FullName() == "telescope.v1.ResourceKind" {
				req.Set(fd, protoreflect.ValueOfEnum(protoreflect.EnumNumber(telescopev1.ResourceKind_RESOURCE_KIND_SOURCE)))
			}
			err := g.Conn.Invoke(admin, "/"+name, req, dynamicpb.NewMessage(m.Output()))
			assert.Equal(t, codes.NotFound, status.Code(err), "%s of something that is not there: %v", name, err)
		}
	}
}
