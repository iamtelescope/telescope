package grpcapi

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/filtering"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/store"
)

type filteredList struct {
	rpc           string
	set           *filtering.Set
	item          proto.Message
	notFilterable []string
	note          string
	more          []*filtering.Set
}

var filteredLists = []filteredList{
	{rpc: "AuditService/ListAuditEvents", set: audit.Filter, item: &telescopev1.AuditEvent{},
		note: "Without `view_audit_log`, `ip` and `user_agent` are not shown and cannot be filtered on."},
	{rpc: "ConnectionService/ListConnections", set: connsdomain.Filter, item: &telescopev1.Connection{}, notFilterable: connsdomain.NotFilterable},
	{rpc: "ConnectionService/ListConnectionDatabases", set: servicesdomain.DatabaseFilter, item: &telescopev1.ConnectionDatabase{}},
	{rpc: "ConnectionService/ListConnectionTables", set: servicesdomain.TableFilter, item: &telescopev1.ConnectionTable{}, notFilterable: servicesdomain.TableNotFilterable},
	{rpc: "SourceService/ListSources", set: sourcesdomain.Filter, item: &telescopev1.Source{}, notFilterable: sourcesdomain.NotFilterable,
		note: "`connection` is compared as the response shows it: empty for a connection the caller cannot read."},
	{rpc: "SavedViewService/ListSavedViews", set: svdomain.Filter, item: &telescopev1.SavedView{}, notFilterable: svdomain.NotFilterable},
	{rpc: "QueryService/QueryDockerContainers", set: querydomain.DockerContainerFilter, item: &telescopev1.DockerContainer{},
		note: "Running containers come first; the order of the rest is the order of the Docker daemon."},
	{rpc: "UserService/ListUsers", set: rbacdomain.UserFilter, item: &telescopev1.User{}, notFilterable: rbacdomain.UserNotFilterable,
		note: "`invite.code` cannot be filtered on. `invite.expired` is false for a user without an invite."},
	{rpc: "ServiceAccountService/ListServiceAccounts", set: sadomain.Filter, item: &telescopev1.ServiceAccount{}, notFilterable: sadomain.NotFilterable},
	{rpc: "ServiceAccountService/ListServiceAccountTokens", set: tokensdomain.Filter, item: &telescopev1.Token{}, notFilterable: tokensdomain.NotFilterable},
	{rpc: "TokenService/ListTokens", set: tokensdomain.Filter, item: &telescopev1.Token{}, notFilterable: tokensdomain.NotFilterable},
	{rpc: "TokenService/ListTokenPermissions", set: rbacdomain.TokenPermissionFilter, item: &telescopev1.TokenPermission{}},
	{rpc: "OAuthGrantService/ListOAuthGrants", set: oauthdomain.GrantFilter, item: &telescopev1.OAuthGrant{}, notFilterable: oauthdomain.GrantNotFilterable},
	{rpc: "GroupService/ListGroups", set: rbacdomain.GroupFilter, item: &telescopev1.Group{}, notFilterable: rbacdomain.GroupNotFilterable},
	{rpc: "GroupService/ListGroupMembers", set: rbacdomain.GroupMemberFilter, item: &telescopev1.GroupMember{}},
	{rpc: "RoleService/ListRoles", set: rbacdomain.RoleFilter, item: &telescopev1.Role{}, notFilterable: rbacdomain.RoleNotFilterable},
	{rpc: "RoleService/ListPermissions", set: rbacdomain.PermissionFilter, item: &telescopev1.Permission{}},
	{rpc: "AccessService/ListRoleBindings", set: rolebinding.Filter(store.RoleBindingObjectSource), item: &telescopev1.RoleBinding{},
		more: []*filtering.Set{
			rolebinding.Filter(store.RoleBindingObjectGlobal),
			rolebinding.Filter(store.RoleBindingObjectConnection),
			rolebinding.Filter(store.RoleBindingObjectServiceAccount),
			rolebinding.SubjectFilter(rolebinding.Subject{Kind: "user", Name: "o'brien"}),
		}},
	{rpc: "AccessService/ListGrantableRoles", set: rbacdomain.GrantableRoleFilter, item: &telescopev1.GrantableRole{}},
	{rpc: "AccessService/ListSubjects", set: rbacdomain.SubjectUserFilter, item: &telescopev1.SubjectSummary{}, notFilterable: rbacdomain.SubjectNotFilterable,
		note: "`subject.kind` is a field of the request. `subject.name` is the username of a person or a service account, or the slug of a group."},
	{rpc: "GuardrailService/ListGuardrails", set: guardrailsdomain.LimitsFilter, item: &telescopev1.Guardrails{},
		notFilterable: guardrailsdomain.LimitsNotFilterable, note: "`rate.period` and `rate_per_user.period` cannot be filtered on."},
	{rpc: "GuardrailService/ListGuardrailOverrides", set: guardrailsdomain.OverrideFilter, item: &telescopev1.GuardrailOverride{},
		notFilterable: guardrailsdomain.OverrideNotFilterable, note: "`rate_per_user.period` cannot be filtered on."},
	{rpc: "GuardrailService/ListSystemGuardrailOverrides", set: guardrailsdomain.SystemOverrideFilter, item: &telescopev1.SystemGuardrailOverride{},
		notFilterable: guardrailsdomain.SystemOverrideNotFilterable},
	{rpc: "GuardrailService/ListGuardrailUsage", set: guardrailsdomain.UsageFilter, item: &telescopev1.GuardrailUsage{},
		notFilterable: guardrailsdomain.UsageNotFilterable},
}

func TestFilters_MatchTheirResources(t *testing.T) {
	for _, l := range filteredLists {
		t.Run(l.rpc, func(t *testing.T) {
			filteringtest.MatchesProto(t, l.set, l.item, l.notFilterable...)
			for _, set := range l.more {
				filteringtest.MatchesProto(t, set, l.item, l.notFilterable...)
				assert.Equal(t, fieldNames(l.set), fieldNames(set), "every set of one list has the same fields")
			}
		})
	}
}

func fieldNames(set *filtering.Set) []string {
	var out []string
	for _, f := range set.Fields() {
		out = append(out, f.Name)
	}
	return out
}

func TestFilters_EveryListTakesOne(t *testing.T) {
	known := map[string]bool{}
	for _, l := range filteredLists {
		known[l.rpc] = true
	}
	var seen []string
	protoregistry.GlobalFiles.RangeFilesByPackage("telescope.v1", func(fd protoreflect.FileDescriptor) bool {
		services := fd.Services()
		for i := range services.Len() {
			methods := services.Get(i).Methods()
			for j := range methods.Len() {
				m := methods.Get(j)
				rpc := string(services.Get(i).Name()) + "/" + string(m.Name())
				seen = append(seen, rpc)
				if !strings.HasPrefix(string(m.Name()), "List") {
					continue
				}
				assert.True(t, known[rpc], "%s has no filter definition", rpc)
				for _, field := range []protoreflect.Name{"filter", "order_by"} {
					assert.NotNil(t, m.Input().Fields().ByName(field), "%s has no %s", rpc, field)
				}
				assert.Nil(t, m.Input().Fields().ByName("query"), "%s still takes query", rpc)
			}
		}
		return true
	})
	for rpc := range known {
		assert.Contains(t, seen, rpc, "%s is in the definitions but not in the API", rpc)
	}
}

const (
	filtersDoc   = "../../../docs/src/content/docs/api/filters.md"
	filtersStart = "<!-- generated: fields -->"
	filtersEnd   = "<!-- end of generated fields -->"
)

func describeType(f filtering.Field) string {
	if f.Values != nil {
		return "one of " + strings.Join(backticked(f.EnumValues()), ", ")
	}
	switch f.FlyQLType() {
	case flyqltype.String:
		return "string"
	case flyqltype.Int, flyqltype.Float:
		return "number"
	case flyqltype.Bool:
		return "`true` or `false`"
	case flyqltype.Date, flyqltype.DateTime:
		return "time, RFC 3339"
	case flyqltype.JSON:
		return "JSON, by path"
	case flyqltype.Array:
		return "list of strings, with `has`"
	}
	return string(f.FlyQLType())
}

func backticked(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}

func renderFilterDocs() string {
	var b strings.Builder
	b.WriteString(filtersStart + "\n")
	for _, l := range filteredLists {
		b.WriteString("\n### " + strings.SplitN(l.rpc, "/", 2)[1] + "\n\n")
		b.WriteString("Fields of `" + string(l.item.ProtoReflect().Descriptor().Name()) + "`:\n\n")
		for _, f := range l.set.Fields() {
			b.WriteString("- `" + f.Name + "`: " + describeType(f) + "\n")
		}
		if len(l.notFilterable) > 0 {
			names := slices.Clone(l.notFilterable)
			b.WriteString("\nNot filterable: " + strings.Join(backticked(names), ", ") + ".\n")
		}
		if l.note != "" {
			b.WriteString("\n" + l.note + "\n")
		}
	}
	b.WriteString("\n" + filtersEnd)
	return b.String()
}

func TestFilters_DocsListEveryField(t *testing.T) {
	raw, err := os.ReadFile(filtersDoc)
	require.NoError(t, err)
	doc := string(raw)
	start, end := strings.Index(doc, filtersStart), strings.Index(doc, filtersEnd)
	require.True(t, start >= 0 && end > start, "the page has no generated section")
	want := renderFilterDocs()
	got := doc[start : end+len(filtersEnd)]
	if got == want {
		return
	}
	if os.Getenv("TELESCOPE_UPDATE_DOCS") != "" {
		require.NoError(t, os.WriteFile(filtersDoc, []byte(doc[:start]+want+doc[end+len(filtersEnd):]), 0o644))
		return
	}
	t.Errorf("%s is out of date with the filter definitions; run the test with TELESCOPE_UPDATE_DOCS=1", filtersDoc)
}
