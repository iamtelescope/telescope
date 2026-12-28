package integration

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/testutil"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

type uiRoute struct {
	rpc     []string
	reason  string
	pending string
}

const consentPage = "the consent page of an MCP sign-in: a person in the browser approves or denies it"

const devicePage = "the code page of a telescopectl sign-in: a person in the browser types the code and approves or denies it"

var uiParity = map[string]uiRoute{
	"DELETE /ui/v1/connections/:slug":                                      {rpc: []string{"ConnectionService/DeleteConnection"}},
	"DELETE /ui/v1/connections/:slug/guardrails/overrides/:subject":        {rpc: []string{"GuardrailService/DeleteGuardrailOverride"}},
	"DELETE /ui/v1/guardrails/system/overrides/:kind/:name":                {rpc: []string{"GuardrailService/DeleteSystemGuardrailOverride"}},
	"DELETE /ui/v1/rbac/groups/:slug":                                      {rpc: []string{"GroupService/DeleteGroup"}},
	"DELETE /ui/v1/rbac/roles/:kind/:slug":                                 {rpc: []string{"RoleService/DeleteRole"}},
	"DELETE /ui/v1/service-accounts/:slug":                                 {rpc: []string{"ServiceAccountService/DeleteServiceAccount"}},
	"DELETE /ui/v1/sources/:slug":                                          {rpc: []string{"SourceService/DeleteSource"}},
	"DELETE /ui/v1/sources/:slug/guardrails/overrides/:subject":            {rpc: []string{"GuardrailService/DeleteGuardrailOverride"}},
	"DELETE /ui/v1/sources/:slug/saved-views/:view_slug":                   {rpc: []string{"SavedViewService/DeleteSavedView"}},
	"GET /ui/v1/audit":                                                     {rpc: []string{"AuditService/ListAuditEvents"}},
	"GET /ui/v1/audit/history/:kind/:name":                                 {rpc: []string{"AuditService/ListAuditEvents"}},
	"GET /ui/v1/audit/mine":                                                {rpc: []string{"AuditService/ListAuditEvents"}},
	"GET /ui/v1/audit/schema":                                              {rpc: []string{"AuditService/GetAuditFilterSchema"}},
	"GET /ui/v1/auth/api-tokens":                                           {rpc: []string{"TokenService/ListTokens"}},
	"GET /ui/v1/auth/api-tokens/permissions":                               {rpc: []string{"TokenService/ListTokenPermissions"}},
	"GET /ui/v1/auth/whoami":                                               {rpc: []string{"IdentityService/WhoAmi"}},
	"GET /ui/v1/connections":                                               {rpc: []string{"ConnectionService/ListConnections"}},
	"GET /ui/v1/connections/:slug":                                         {rpc: []string{"ConnectionService/GetConnection"}},
	"GET /ui/v1/connections/:slug/databases":                               {rpc: []string{"ConnectionService/ListConnectionDatabases"}},
	"GET /ui/v1/connections/:slug/grantable-roles":                         {rpc: []string{"AccessService/ListGrantableRoles"}},
	"GET /ui/v1/connections/:slug/guardrails":                              {rpc: []string{"GuardrailService/GetGuardrails"}},
	"GET /ui/v1/connections/:slug/guardrails/overrides":                    {rpc: []string{"GuardrailService/ListGuardrailOverrides"}},
	"GET /ui/v1/connections/:slug/role-bindings":                           {rpc: []string{"AccessService/ListRoleBindings"}},
	"GET /ui/v1/connections/:slug/status":                                  {rpc: []string{"ConnectionService/GetConnectionStatus"}},
	"GET /ui/v1/connections/:slug/table":                                   {rpc: []string{"ConnectionService/GetConnectionTable"}},
	"GET /ui/v1/connections/:slug/tables":                                  {rpc: []string{"ConnectionService/ListConnectionTables"}},
	"GET /ui/v1/guardrails":                                                {rpc: []string{"GuardrailService/ListGuardrails"}},
	"GET /ui/v1/guardrails/system":                                         {rpc: []string{"GuardrailService/GetSystemGuardrails"}},
	"GET /ui/v1/guardrails/system/overrides":                               {rpc: []string{"GuardrailService/ListSystemGuardrailOverrides"}},
	"GET /ui/v1/guardrails/system/overrides/:kind/:name":                   {rpc: []string{"GuardrailService/GetSystemGuardrailOverride"}},
	"GET /ui/v1/guardrails/system/quota":                                   {rpc: []string{"GuardrailService/GetSystemQuota"}},
	"GET /ui/v1/guardrails/usage":                                          {rpc: []string{"GuardrailService/ListGuardrailUsage"}},
	"GET /ui/v1/rbac/grantable-roles":                                      {rpc: []string{"AccessService/ListGrantableRoles"}},
	"GET /ui/v1/rbac/groups":                                               {rpc: []string{"GroupService/ListGroups"}},
	"GET /ui/v1/rbac/groups/:slug":                                         {rpc: []string{"GroupService/GetGroup"}},
	"GET /ui/v1/rbac/groups/:slug/members":                                 {rpc: []string{"GroupService/ListGroupMembers"}},
	"GET /ui/v1/rbac/groups/:slug/orphaned-service-accounts":               {rpc: []string{"ServiceAccountService/GetOrphanedServiceAccounts"}},
	"GET /ui/v1/rbac/role-permissions/:kind":                               {rpc: []string{"RoleService/ListPermissions"}},
	"GET /ui/v1/rbac/roles":                                                {rpc: []string{"RoleService/ListRoles"}},
	"GET /ui/v1/rbac/roles/:kind/:slug":                                    {rpc: []string{"RoleService/GetRole"}},
	"GET /ui/v1/oauth/requests/:id":                                        {reason: consentPage},
	"POST /ui/v1/oauth/requests/:id/approve":                               {reason: consentPage},
	"POST /ui/v1/oauth/requests/:id/deny":                                  {reason: consentPage},
	"POST /ui/v1/oauth/device/lookup":                                      {reason: devicePage},
	"POST /ui/v1/oauth/device/:id/approve":                                 {reason: devicePage},
	"POST /ui/v1/oauth/device/:id/deny":                                    {reason: devicePage},
	"GET /ui/v1/oauth/connections":                                         {rpc: []string{"OAuthGrantService/ListOAuthGrants"}},
	"GET /ui/v1/oauth/connections/:slug":                                   {rpc: []string{"OAuthGrantService/GetOAuthGrant"}},
	"PATCH /ui/v1/oauth/connections/:slug":                                 {rpc: []string{"OAuthGrantService/UpdateOAuthGrant"}},
	"DELETE /ui/v1/oauth/connections/:slug":                                {rpc: []string{"OAuthGrantService/DeleteOAuthGrant"}},
	"GET /ui/v1/rbac/simple-groups":                                        {rpc: []string{"AccessService/ListSubjects"}},
	"GET /ui/v1/rbac/simple-users":                                         {rpc: []string{"AccessService/ListSubjects"}},
	"GET /ui/v1/rbac/users":                                                {rpc: []string{"UserService/ListUsers"}},
	"GET /ui/v1/rbac/users/:username":                                      {rpc: []string{"UserService/GetUser"}},
	"GET /ui/v1/rbac/users/:username/guardrail-overrides":                  {rpc: []string{"GuardrailService/ListGuardrailOverrides"}},
	"GET /ui/v1/rbac/users/:username/orphaned-service-accounts":            {rpc: []string{"ServiceAccountService/GetOrphanedServiceAccounts"}},
	"GET /ui/v1/service-accounts":                                          {rpc: []string{"ServiceAccountService/ListServiceAccounts"}},
	"GET /ui/v1/service-accounts/:slug":                                    {rpc: []string{"ServiceAccountService/GetServiceAccount"}},
	"GET /ui/v1/service-accounts/:slug/grantable-roles":                    {rpc: []string{"AccessService/ListGrantableRoles"}},
	"GET /ui/v1/service-accounts/:slug/grants":                             {rpc: []string{"AccessService/ListRoleBindings"}},
	"GET /ui/v1/service-accounts/:slug/guardrail-overrides":                {rpc: []string{"GuardrailService/ListGuardrailOverrides"}},
	"GET /ui/v1/service-accounts/:slug/orphaned-service-accounts":          {rpc: []string{"ServiceAccountService/GetOrphanedServiceAccounts"}},
	"GET /ui/v1/service-accounts/:slug/role-bindings":                      {rpc: []string{"AccessService/ListRoleBindings"}},
	"GET /ui/v1/service-accounts/:slug/tokens":                             {rpc: []string{"ServiceAccountService/ListServiceAccountTokens"}},
	"GET /ui/v1/sources":                                                   {rpc: []string{"SourceService/ListSources"}},
	"GET /ui/v1/sources/:slug":                                             {rpc: []string{"SourceService/GetSource"}},
	"GET /ui/v1/sources/:slug/context-columns-data":                        {rpc: []string{"QueryService/QueryDockerContainers", "SourceService/GetKubernetesMetadataStatus"}},
	"GET /ui/v1/sources/:slug/grantable-roles":                             {rpc: []string{"AccessService/ListGrantableRoles"}},
	"GET /ui/v1/sources/:slug/guardrails":                                  {rpc: []string{"GuardrailService/GetGuardrails"}},
	"GET /ui/v1/sources/:slug/guardrails/overrides":                        {rpc: []string{"GuardrailService/ListGuardrailOverrides"}},
	"GET /ui/v1/sources/:slug/metadata-status":                             {rpc: []string{"SourceService/GetKubernetesMetadataStatus"}},
	"GET /ui/v1/sources/:slug/quota":                                       {rpc: []string{"GuardrailService/GetQuota"}},
	"GET /ui/v1/sources/:slug/role-bindings":                               {rpc: []string{"AccessService/ListRoleBindings"}},
	"GET /ui/v1/sources/:slug/saved-views":                                 {rpc: []string{"SavedViewService/ListSavedViews"}},
	"GET /ui/v1/sources/:slug/saved-views/:view_slug":                      {rpc: []string{"SavedViewService/GetSavedView"}},
	"GET /ui/v1/sources/:slug/status":                                      {rpc: []string{"SourceService/GetSourceStatus"}},
	"GET /ui/v1/system-settings":                                           {rpc: []string{"SystemSettingsService/GetSystemSettings"}},
	"GET /ui/v1/version":                                                   {rpc: []string{"IdentityService/GetVersion"}},
	"PATCH /ui/v1/connections/:slug":                                       {rpc: []string{"ConnectionService/UpdateConnection"}},
	"PATCH /ui/v1/connections/:slug/guardrails":                            {rpc: []string{"GuardrailService/UpdateGuardrails"}},
	"PATCH /ui/v1/connections/:slug/guardrails/overrides/:subject":         {rpc: []string{"GuardrailService/UpdateGuardrailOverride"}},
	"PATCH /ui/v1/guardrails/system":                                       {rpc: []string{"GuardrailService/UpdateSystemGuardrails"}},
	"PATCH /ui/v1/guardrails/system/overrides/:kind/:name":                 {rpc: []string{"GuardrailService/UpdateSystemGuardrailOverride"}},
	"PATCH /ui/v1/rbac/groups/:slug":                                       {rpc: []string{"GroupService/UpdateGroup"}},
	"PATCH /ui/v1/rbac/roles/:kind/:slug":                                  {rpc: []string{"RoleService/UpdateRole"}},
	"PATCH /ui/v1/service-accounts/:slug":                                  {rpc: []string{"ServiceAccountService/UpdateServiceAccount"}},
	"PATCH /ui/v1/sources/:slug":                                           {rpc: []string{"SourceService/UpdateSource"}},
	"PATCH /ui/v1/sources/:slug/guardrails":                                {rpc: []string{"GuardrailService/UpdateGuardrails"}},
	"PATCH /ui/v1/sources/:slug/guardrails/overrides/:subject":             {rpc: []string{"GuardrailService/UpdateGuardrailOverride"}},
	"PATCH /ui/v1/sources/:slug/saved-views/:view_slug":                    {rpc: []string{"SavedViewService/UpdateSavedView"}},
	"PATCH /ui/v1/system-settings":                                         {rpc: []string{"SystemSettingsService/UpdateSystemSettings"}},
	"POST /ui/v1/auth/api-tokens":                                          {rpc: []string{"TokenService/CreateToken"}},
	"POST /ui/v1/auth/api-tokens/delete":                                   {rpc: []string{"TokenService/DeleteToken"}},
	"POST /ui/v1/connections":                                              {rpc: []string{"ConnectionService/CreateConnection"}},
	"POST /ui/v1/connections/:slug/grant-role":                             {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/connections/:slug/guardrails/overrides":                   {rpc: []string{"GuardrailService/CreateGuardrailOverride"}},
	"POST /ui/v1/connections/:slug/revoke-role":                            {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/connections/:slug/test":                                   {rpc: []string{"ConnectionService/TestConnection"}},
	"POST /ui/v1/guardrails/system/overrides":                              {rpc: []string{"GuardrailService/CreateSystemGuardrailOverride"}},
	"POST /ui/v1/rbac/groups":                                              {rpc: []string{"GroupService/CreateGroup"}},
	"POST /ui/v1/rbac/groups/:slug/add-users":                              {rpc: []string{"GroupService/AddGroupMembers"}},
	"POST /ui/v1/rbac/groups/:slug/grant-role":                             {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/rbac/groups/:slug/remove-users":                           {rpc: []string{"GroupService/RemoveGroupMembers"}},
	"POST /ui/v1/rbac/groups/:slug/revoke-role":                            {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/rbac/roles":                                               {rpc: []string{"RoleService/CreateRole"}},
	"POST /ui/v1/rbac/service-accounts/:slug/grant-role":                   {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/rbac/service-accounts/:slug/revoke-role":                  {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/rbac/users":                                               {rpc: []string{"UserService/CreateUser"}},
	"POST /ui/v1/rbac/users/:username/grant-role":                          {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/rbac/users/:username/regenerate-invite":                   {rpc: []string{"UserService/RegenerateInvite"}},
	"POST /ui/v1/rbac/users/:username/revoke-role":                         {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/rbac/users/:username/set-active":                          {rpc: []string{"UserService/SetUserActive"}},
	"POST /ui/v1/service-accounts":                                         {rpc: []string{"ServiceAccountService/CreateServiceAccount"}},
	"POST /ui/v1/service-accounts/:slug/grant-role":                        {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/service-accounts/:slug/revoke-role":                       {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/service-accounts/:slug/tokens":                            {rpc: []string{"ServiceAccountService/CreateServiceAccountToken"}},
	"POST /ui/v1/service-accounts/:slug/tokens/delete":                     {rpc: []string{"ServiceAccountService/DeleteServiceAccountToken"}},
	"POST /ui/v1/services/test-connection/:kind":                           {rpc: []string{"ConnectionService/TestConnection"}},
	"POST /ui/v1/sources":                                                  {rpc: []string{"SourceService/CreateSource"}},
	"POST /ui/v1/sources/:slug/autocomplete":                               {rpc: []string{"QueryService/QueryColumnValues"}},
	"POST /ui/v1/sources/:slug/context-column-data":                        {rpc: []string{"QueryService/QueryKubernetesScope", "QueryService/QueryKubernetesStreams", "QueryService/QueryDockerContainers"}},
	"POST /ui/v1/sources/:slug/data":                                       {rpc: []string{"QueryService/QueryLogs"}},
	"POST /ui/v1/sources/:slug/data/next":                                  {rpc: []string{"QueryService/QueryLogs"}},
	"POST /ui/v1/sources/:slug/data-and-graph":                             {rpc: []string{"QueryService/QueryLogs", "QueryService/QueryHistogram"}},
	"POST /ui/v1/sources/:slug/facets":                                     {rpc: []string{"QueryService/QueryFacets"}},
	"POST /ui/v1/sources/:slug/grant-role":                                 {rpc: []string{"AccessService/GrantRole"}},
	"POST /ui/v1/sources/:slug/graph-data":                                 {rpc: []string{"QueryService/QueryHistogram"}},
	"POST /ui/v1/sources/:slug/guardrails/overrides":                       {rpc: []string{"GuardrailService/CreateGuardrailOverride"}},
	"POST /ui/v1/sources/:slug/json-keys":                                  {rpc: []string{"QueryService/QueryColumnKeys"}},
	"POST /ui/v1/sources/:slug/revoke-role":                                {rpc: []string{"AccessService/RevokeRole"}},
	"POST /ui/v1/sources/:slug/saved-views":                                {rpc: []string{"SavedViewService/CreateSavedView"}},
	"POST /ui/v1/sources/:slug/scope-values":                               {rpc: []string{"QueryService/QueryScopeValues"}},
	"POST /ui/v1/services/get-source-schema/:kind":                         {rpc: []string{"ConnectionService/GetConnectionTable"}},
	"POST /ui/v1/system-settings/unmanage":                                 {rpc: []string{"SystemSettingsService/UpdateSystemSettings"}},
	"POST /ui/v1/rbac/users/:username/unmanage":                            {rpc: []string{"UserService/SetUserManager"}},
	"POST /ui/v1/rbac/users/:username/unmanage-role":                       {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/rbac/groups/:slug/unmanage":                               {rpc: []string{"GroupService/UpdateGroup"}},
	"POST /ui/v1/rbac/groups/:slug/unmanage-role":                          {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/rbac/service-accounts/:slug/unmanage-role":                {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/rbac/roles/:kind/:slug/unmanage":                          {rpc: []string{"RoleService/UpdateRole"}},
	"POST /ui/v1/guardrails/system/unmanage":                               {rpc: []string{"GuardrailService/UpdateSystemGuardrails"}},
	"POST /ui/v1/guardrails/system/overrides/:kind/:name/unmanage":         {rpc: []string{"GuardrailService/UpdateSystemGuardrailOverride"}},
	"POST /ui/v1/connections/:slug/guardrails/unmanage":                    {rpc: []string{"GuardrailService/UpdateGuardrails"}},
	"POST /ui/v1/sources/:slug/guardrails/unmanage":                        {rpc: []string{"GuardrailService/UpdateGuardrails"}},
	"POST /ui/v1/connections/:slug/guardrails/overrides/:subject/unmanage": {rpc: []string{"GuardrailService/UpdateGuardrailOverride"}},
	"POST /ui/v1/sources/:slug/guardrails/overrides/:subject/unmanage":     {rpc: []string{"GuardrailService/UpdateGuardrailOverride"}},
	"POST /ui/v1/sources/:slug/saved-views/:view_slug/unmanage":            {rpc: []string{"SavedViewService/UpdateSavedView"}},
	"POST /ui/v1/service-accounts/:slug/unmanage":                          {rpc: []string{"ServiceAccountService/UpdateServiceAccount"}},
	"POST /ui/v1/service-accounts/:slug/unmanage-role":                     {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/connections/:slug/unmanage":                               {rpc: []string{"ConnectionService/UpdateConnection"}},
	"POST /ui/v1/connections/:slug/unmanage-role":                          {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/sources/:slug/unmanage":                                   {rpc: []string{"SourceService/UpdateSource"}},
	"POST /ui/v1/sources/:slug/unmanage-role":                              {rpc: []string{"AccessService/SetRoleBindingManager"}},
	"POST /ui/v1/connections/:slug/contexts":                               {rpc: []string{"ConnectionService/TestConnection"}},
	"POST /ui/v1/connections/:slug/test-context":                           {rpc: []string{"ConnectionService/TestConnection"}},
	"POST /ui/v1/services/list-contexts/:kind":                             {rpc: []string{"ConnectionService/TestConnection"}},
	"POST /ui/v1/services/test-context/:kind":                              {rpc: []string{"ConnectionService/TestConnection"}},
	"GET /ui/v1/sources/:slug/collection":                                  {rpc: []string{"SourceService/GetKubernetesMetadataStatus"}},
	"POST /ui/v1/services/preview-namespaces/:kind":                        {reason: "help for the form of a source that is not saved yet; it reads the clusters and keeps nothing"},
	"GET /ui/v1/sources/:slug/collected-pods":                              {reason: "a view of the metadata cache for a person who looks into the collector; a client reads the pods it may query through QueryKubernetesStreams"},
	"GET /ui/v1/config":                                                    {reason: "settings of the web page itself; a gRPC client needs none of them"},
}

func publicMethods() map[string]bool {
	out := map[string]bool{}
	protoregistry.GlobalFiles.RangeFilesByPackage("telescope.v1", func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			svc := fd.Services().Get(i)
			for j := range svc.Methods().Len() {
				out[string(svc.Name())+"/"+string(svc.Methods().Get(j).Name())] = true
			}
		}
		return true
	})
	return out
}

func TestUIParity_EveryUIRouteHasAnRPCOrAReason(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouterWithRoutes(t, s, oauthhandler.NewHandler(oauthhandler.Options{}))
	methods := publicMethods()
	var missing []string
	seen := map[string]bool{}
	for _, r := range engine.Routes() {
		if !strings.HasPrefix(r.Path, "/ui/v1/") {
			continue
		}
		key := r.Method + " " + r.Path
		seen[key] = true
		row, ok := uiParity[key]
		if !ok {
			missing = append(missing, key)
			continue
		}
		set := 0
		for _, given := range []bool{len(row.rpc) > 0, row.reason != "", row.pending != ""} {
			if given {
				set++
			}
		}
		assert.Equal(t, 1, set, "%s: exactly one of rpc, reason and pending", key)
		for _, rpc := range row.rpc {
			assert.True(t, methods[rpc], "%s names %s, which is not in the public API", key, rpc)
		}
	}
	sort.Strings(missing)
	assert.Empty(t, missing, "routes of /ui/v1 without a row: name the RPC that does the same, or say why there is none")
	for key := range uiParity {
		assert.True(t, seen[key], "the table names %s, which the server does not serve", key)
	}
}
