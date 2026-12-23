package tools_test

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/mcpapi/tools"
)

type coverage struct {
	tool    string
	skip    string
	pending string
}

const (
	returnsSecret = "the answer holds a secret, and no secret goes through MCP"
	exploration   = "the exploration tools of step 8 do this in a form made for a model"
	screenParity  = "a screen of the web UI and telescopectl; no task of a model needs it"
	ownGrants     = "a model does not manage what its user let it and other clients do; the web UI and telescopectl do, and a client ends its own grant with revoke_current_token"
)

var grpcCoverage = map[string]coverage{
	"IdentityService.WhoAmi":     {tool: "whoami"},
	"IdentityService.GetVersion": {tool: "get_version"},

	"SourceService.ListSources":                 {tool: "list_sources"},
	"SourceService.GetSource":                   {tool: "get_source"},
	"SourceService.CreateSource":                {tool: "create_source"},
	"SourceService.UpdateSource":                {tool: "update_source"},
	"SourceService.DeleteSource":                {tool: "delete_source"},
	"SourceService.GetSourceStatus":             {skip: screenParity},
	"SourceService.GetKubernetesMetadataStatus": {skip: screenParity},

	"ConnectionService.ListConnections":         {tool: "list_connections"},
	"ConnectionService.GetConnection":           {tool: "get_connection"},
	"ConnectionService.CreateConnection":        {tool: "create_connection"},
	"ConnectionService.UpdateConnection":        {tool: "update_connection"},
	"ConnectionService.DeleteConnection":        {tool: "delete_connection"},
	"ConnectionService.TestConnection":          {tool: "test_connection"},
	"ConnectionService.ListConnectionDatabases": {tool: "list_connection_databases"},
	"ConnectionService.ListConnectionTables":    {tool: "list_connection_tables"},
	"ConnectionService.GetConnectionTable":      {tool: "get_connection_table"},
	"ConnectionService.GetConnectionStatus":     {skip: screenParity},

	"SavedViewService.ListSavedViews":  {tool: "list_saved_views"},
	"SavedViewService.GetSavedView":    {tool: "get_saved_view"},
	"SavedViewService.CreateSavedView": {tool: "create_saved_view"},
	"SavedViewService.UpdateSavedView": {tool: "update_saved_view"},
	"SavedViewService.DeleteSavedView": {tool: "delete_saved_view"},

	"QueryService.QueryLogs":              {tool: "query_logs"},
	"QueryService.QueryHistogram":         {tool: "count_logs"},
	"QueryService.QueryFacets":            {tool: "list_facets"},
	"QueryService.QueryColumnKeys":        {tool: "list_column_keys"},
	"QueryService.QueryScopeValues":       {tool: "list_scope_values"},
	"QueryService.QueryKubernetesScope":   {tool: "list_kubernetes_scope"},
	"QueryService.QueryKubernetesStreams": {skip: exploration},
	"QueryService.QueryDockerContainers":  {skip: exploration},
	"QueryService.QueryColumnValues":      {skip: exploration},
	"QueryService.TailLogs":               {skip: "a stream that stays open has no place in a tool call, which returns once"},
	"QueryService.ValidateQuery":          {tool: "validate_query"},

	"RoleService.ListRoles":       {tool: "list_roles"},
	"RoleService.GetRole":         {tool: "get_role"},
	"RoleService.CreateRole":      {tool: "create_role"},
	"RoleService.UpdateRole":      {tool: "update_role"},
	"RoleService.DeleteRole":      {tool: "delete_role"},
	"RoleService.ListPermissions": {tool: "list_permissions"},

	"GroupService.ListGroups":         {tool: "list_groups"},
	"GroupService.GetGroup":           {tool: "get_group"},
	"GroupService.CreateGroup":        {tool: "create_group"},
	"GroupService.UpdateGroup":        {tool: "update_group"},
	"GroupService.DeleteGroup":        {tool: "delete_group"},
	"GroupService.ListGroupMembers":   {tool: "list_group_members"},
	"GroupService.AddGroupMembers":    {tool: "add_group_members"},
	"GroupService.RemoveGroupMembers": {tool: "remove_group_members"},
	"GroupService.SetGroupMembers":    {skip: "the whole list at once is for declarative tools such as Terraform; an agent adds and removes members one change at a time"},

	"AccessService.ListRoleBindings":      {tool: "list_role_bindings"},
	"AccessService.GrantRole":             {tool: "grant_role"},
	"AccessService.RevokeRole":            {tool: "revoke_role"},
	"AccessService.SetRoleBindingManager": {skip: "the manager label belongs to the tool that manages the binding; an agent does not take objects over"},
	"AccessService.SetRoleBindings":       {skip: "the whole list at once is for declarative tools such as Terraform; an agent grants and revokes one role at a time"},
	"AccessService.ListGrantableRoles":    {skip: "grant_role names the permissions the caller lacks when it refuses"},
	"AccessService.ListSubjects":          {skip: screenParity},

	"UserService.ListUsers":        {tool: "list_users"},
	"UserService.GetUser":          {tool: "get_user"},
	"UserService.SetUserActive":    {tool: "set_user_active"},
	"UserService.SetUserManager":   {skip: "the manager label belongs to the tool that manages the user; an agent does not take objects over"},
	"UserService.CreateUser":       {skip: returnsSecret},
	"UserService.RegenerateInvite": {skip: returnsSecret},

	"ServiceAccountService.ListServiceAccounts":        {tool: "list_service_accounts"},
	"ServiceAccountService.GetServiceAccount":          {tool: "get_service_account"},
	"ServiceAccountService.CreateServiceAccount":       {tool: "create_service_account"},
	"ServiceAccountService.UpdateServiceAccount":       {tool: "update_service_account"},
	"ServiceAccountService.DeleteServiceAccount":       {tool: "delete_service_account"},
	"ServiceAccountService.ListServiceAccountTokens":   {tool: "list_service_account_keys"},
	"ServiceAccountService.DeleteServiceAccountToken":  {tool: "delete_service_account_key"},
	"ServiceAccountService.CreateServiceAccountToken":  {skip: returnsSecret},
	"ServiceAccountService.GetOrphanedServiceAccounts": {skip: screenParity},

	"TokenService.ListTokens":           {tool: "list_keys"},
	"TokenService.DeleteToken":          {tool: "delete_key"},
	"TokenService.ListTokenPermissions": {tool: "list_key_permissions"},
	"TokenService.CreateToken":          {skip: returnsSecret},

	"OAuthGrantService.ListOAuthGrants":  {skip: ownGrants},
	"OAuthGrantService.GetOAuthGrant":    {skip: ownGrants},
	"OAuthGrantService.UpdateOAuthGrant": {skip: ownGrants},
	"OAuthGrantService.DeleteOAuthGrant": {skip: ownGrants},

	"GuardrailService.GetQuota":                      {tool: "get_quota"},
	"GuardrailService.GetGuardrails":                 {tool: "get_guardrails"},
	"GuardrailService.GetDefaultGuardrails":          {skip: "the starting limits are for declarative tools that plan a new connection or source; get_guardrails shows the limits that apply"},
	"GuardrailService.UpdateGuardrails":              {tool: "update_guardrails"},
	"GuardrailService.ListGuardrailUsage":            {tool: "list_guardrail_usage"},
	"GuardrailService.ListGuardrailOverrides":        {tool: "list_guardrail_overrides"},
	"GuardrailService.GetGuardrailOverride":          {tool: "get_guardrail_override"},
	"GuardrailService.CreateGuardrailOverride":       {tool: "create_guardrail_override"},
	"GuardrailService.UpdateGuardrailOverride":       {tool: "update_guardrail_override"},
	"GuardrailService.DeleteGuardrailOverride":       {tool: "delete_guardrail_override"},
	"GuardrailService.GetSystemGuardrails":           {tool: "get_system_guardrails"},
	"GuardrailService.UpdateSystemGuardrails":        {tool: "update_system_guardrails"},
	"GuardrailService.ListSystemGuardrailOverrides":  {tool: "list_system_guardrail_overrides"},
	"GuardrailService.GetSystemGuardrailOverride":    {tool: "get_system_guardrail_override"},
	"GuardrailService.CreateSystemGuardrailOverride": {tool: "create_system_guardrail_override"},
	"GuardrailService.UpdateSystemGuardrailOverride": {tool: "update_system_guardrail_override"},
	"GuardrailService.DeleteSystemGuardrailOverride": {tool: "delete_system_guardrail_override"},
	"GuardrailService.GetSystemQuota":                {tool: "get_system_quota"},
	"GuardrailService.ListGuardrails":                {skip: screenParity},

	"SystemSettingsService.GetSystemSettings":    {tool: "get_system_settings"},
	"SystemSettingsService.UpdateSystemSettings": {tool: "update_system_settings"},

	"AuditService.ListAuditEvents":      {tool: "list_audit_events"},
	"AuditService.GetAuditFilterSchema": {skip: screenParity},
}

var toolsWithoutMethod = map[string]string{
	"revoke_current_token": "any token may revoke itself; DeleteToken needs manage_own_tokens and a slug",
	"get_flyql_reference":  "the text of the query language; the public API has no method for it",
}

var secretNames = []string{
	"password", "secret", "token", "client_cert_key", "client_key_data", "kubeconfig", "private_key", "invite", "code",
}

const maxDescriptionBytes = 128 << 10

func grpcMethods(t *testing.T) []string {
	t.Helper()
	var out []string
	protoregistry.GlobalFiles.RangeFilesByPackage("telescope.v1", func(fd protoreflect.FileDescriptor) bool {
		for i := 0; i < fd.Services().Len(); i++ {
			svc := fd.Services().Get(i)
			for j := 0; j < svc.Methods().Len(); j++ {
				out = append(out, string(svc.Name())+"."+string(svc.Methods().Get(j).Name()))
			}
		}
		return true
	})
	require.NotEmpty(t, out)
	sort.Strings(out)
	return out
}

func allTools() map[string]mcpapi.Tool {
	out := map[string]mcpapi.Tool{}
	for _, tool := range tools.All(tools.Deps{}) {
		out[tool.Spec().Name] = tool
	}
	return out
}

func TestEveryMethodOfThePublicAPIHasAToolOrAReason(t *testing.T) {
	have := allTools()
	methods := grpcMethods(t)
	named := map[string]bool{}
	for _, method := range methods {
		c, ok := grpcCoverage[method]
		if !assert.True(t, ok, "%s is not in the table: give it a tool, or a reason to have none", method) {
			continue
		}
		set := 0
		for _, v := range []string{c.tool, c.skip, c.pending} {
			if v != "" {
				set++
			}
		}
		assert.Equal(t, 1, set, "%s: exactly one of tool, skip and pending", method)
		if c.tool != "" {
			_, exists := have[c.tool]
			assert.True(t, exists, "%s names the tool %q, which does not exist", method, c.tool)
			named[c.tool] = true
		}
	}
	for method := range grpcCoverage {
		assert.Contains(t, methods, method, "the table names a method that is not in the contract")
	}
	for name := range have {
		_, standalone := toolsWithoutMethod[name]
		assert.True(t, named[name] || standalone, "the tool %q stands for no method and has no reason to", name)
	}
}

func propertyNames(t *testing.T, raw []byte) []string {
	t.Helper()
	var names []string
	var walk func(v any)
	walk = func(v any) {
		switch node := v.(type) {
		case map[string]any:
			if props, ok := node["properties"].(map[string]any); ok {
				for name := range props {
					names = append(names, name)
				}
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	var schema any
	require.NoError(t, json.Unmarshal(raw, &schema))
	walk(schema)
	return names
}

func TestNoToolTakesASecret(t *testing.T) {
	for name, tool := range allTools() {
		raw, err := tool.InputSchema()
		require.NoError(t, err, name)
		for _, prop := range propertyNames(t, raw) {
			for _, secret := range secretNames {
				assert.NotContains(t, strings.ToLower(prop), secret, "the tool %s takes %q", name, prop)
			}
		}
	}
}

func TestEveryToolIsDescribedAndTheWholeListFitsTheBudget(t *testing.T) {
	total := 0
	for name, tool := range allTools() {
		spec := tool.Spec()
		assert.Regexp(t, `^[a-z][a-z0-9_]*$`, name)
		assert.NotEmpty(t, spec.Title, name)
		assert.GreaterOrEqual(t, len(spec.Description), 20, name)
		assert.NotNil(t, spec.Visible, name)
		assert.NotEmpty(t, spec.Needs, name)
		assert.False(t, spec.ReadOnly && spec.Destructive, "%s is marked read-only and destructive", name)
		raw, err := tool.InputSchema()
		require.NoError(t, err, name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(raw, &schema))
		assert.Equal(t, "object", schema["type"], name)
		assert.Equal(t, false, schema["additionalProperties"], "%s must refuse fields it does not know", name)
		total += len(spec.Name) + len(spec.Title) + len(spec.Description) + len(raw)
	}
	t.Logf("%d tools, %d bytes of names, descriptions and schemas", len(allTools()), total)
	assert.LessOrEqual(t, total, maxDescriptionBytes)
}
