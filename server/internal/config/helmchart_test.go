package config

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func renderChartConfig(t *testing.T, sets ...string) string {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	const chart = "../../../helm"
	if _, err := os.Stat(chart); err != nil {
		t.Skipf("no helm/ directory in this tree: %v", err)
	}
	args := []string{"template", "t", chart, "--show-only", "templates/configmap.yaml"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	out, err := exec.Command(helm, args...).Output()
	require.NoError(t, err, "helm template %v", sets)
	if i := bytes.Index(out, []byte("---\n")); i >= 0 {
		out = out[i:]
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	require.NoError(t, yaml.Unmarshal(out, &cm))
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(cm.Data["config.yaml"]), 0o600))
	return path
}

func TestHelmChart_DefaultsLoad(t *testing.T) {
	t.Setenv("TELESCOPE_ENCRYPTION_KEY", "3q2+796tvu/erb7v3q2+796tvu/erb7v3q2+796tvu8=")
	cfg, err := Load(renderChartConfig(t))
	require.NoError(t, err)
	assert.Equal(t, ":8080", cfg.HTTP.Addr)
	assert.Empty(t, cfg.HTTP.FrameAncestors)
	assert.Empty(t, cfg.HTTP.CSRFTrustedOrigins)
	assert.False(t, cfg.GRPC.TLSEnabled())
	assert.Equal(t, ClientIPFull, cfg.Privacy.ClientIP)
	assert.Equal(t, 90, *cfg.Audit.DeletedRetentionDays)
	assert.Equal(t, "info", cfg.Log.Level)
	assert.True(t, cfg.Datasources.Kubernetes.Workers.Poller.RunsInProcess())
	assert.False(t, cfg.Datasources.Kubernetes.Kubeconfig.IsEnabled(), "the chart keeps the kubeconfig mode off")
	assert.Empty(t, cfg.Datasources.Kubernetes.Kubeconfig.AllowedPaths)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 100, MaxIdleConns: 2, IdleTimeout: time.Minute}, cfg.Datasources.ClickHouse.Pool)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 100, MaxIdleConns: 2, IdleTimeout: time.Minute}, cfg.Datasources.StarRocks.Pool)
	assert.False(t, cfg.Datasources.ClickHouse.LogQueries)
	assert.Zero(t, cfg.Database.Pool.MaxConns, "the chart leaves the size of the Postgres pool to the server")
	assert.True(t, cfg.MCP.IsEnabled())
	assert.Empty(t, cfg.MCP.AllowedOrigins)
	assert.Equal(t, 50, *cfg.MCP.Logs.DefaultRows)
	assert.Equal(t, 500, *cfg.MCP.Logs.MaxRows)
	assert.Equal(t, 32768, *cfg.MCP.Logs.DefaultBytes)
	assert.Equal(t, 131072, *cfg.MCP.Logs.MaxBytes)
	assert.Equal(t, time.Hour, cfg.OAuth.AccessTokenTTL)
	assert.Equal(t, 720*time.Hour, cfg.OAuth.RefreshTokenTTL)
	assert.Equal(t, 720*time.Hour, cfg.OAuth.ManageMaxTTL)
	assert.True(t, cfg.OAuth.ClientDocuments.IsEnabled())
	assert.Equal(t, 5*time.Second, cfg.OAuth.ClientDocuments.Timeout)
	assert.Equal(t, 65536, *cfg.OAuth.ClientDocuments.MaxBytes)
	assert.Equal(t, 15*time.Minute, cfg.OAuth.ClientDocuments.CacheTTL)
	assert.Equal(t, 1000, *cfg.OAuth.ClientDocuments.CacheEntries)
	assert.Equal(t, 4, *cfg.OAuth.ClientDocuments.MaxConcurrent)
	assert.False(t, cfg.OAuth.DeviceFlow.Enabled)
	assert.Equal(t, 168*time.Hour, cfg.OAuth.DeviceFlow.MaxTTL)
	assert.Empty(t, cfg.DeprecatedKeys())
}

func TestHelmChart_TheOldPlaceOfOAuthStillWorks(t *testing.T) {
	t.Setenv("TELESCOPE_ENCRYPTION_KEY", "3q2+796tvu/erb7v3q2+796tvu/erb7v3q2+796tvu8=")
	cfg, err := Load(renderChartConfig(t,
		"config.mcp.oauth.access_token_ttl=15m",
		"config.mcp.oauth.client_documents.enabled=false",
	))
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.OAuth.AccessTokenTTL)
	assert.False(t, cfg.OAuth.ClientDocuments.IsEnabled())
	assert.Equal(t, 720*time.Hour, cfg.OAuth.RefreshTokenTTL, "a key the old block does not name keeps its value")
}

func TestHelmChart_EveryKeyReachesTheServer(t *testing.T) {
	t.Setenv("TELESCOPE_ENCRYPTION_KEY", "3q2+796tvu/erb7v3q2+796tvu/erb7v3q2+796tvu8=")
	t.Setenv("GITHUB_SECRET", "gh")
	t.Setenv("OIDC_KEYCLOAK_PROD_CLIENT_SECRET", "kc")
	t.Setenv("OIDC_ENTRA_CLIENT_SECRET", "en")
	path := renderChartConfig(t,
		"config.http.public_base_url=https://telescope.example.com",
		"config.http.trusted_proxies={10.0.0.0/8}",
		"config.http.shutdown_delay=5s",
		"config.http.frame_ancestors={'self',https://portal.example.com}",
		"config.http.csrf_trusted_origins={https://portal.example.com}",
		"grpc.tls.secretName=grpc-cert",
		"config.limits.max_saved_views_per_user=7",
		"config.auth.providers.github.enabled=true",
		"config.auth.providers.github.client_id=cid",
		"config.auth.providers.github.organizations={acme}",
		"config.auth.providers.github.default_group=gh-users",
		"config.auth.providers.oidc[0].slug=keycloak-prod",
		"config.auth.providers.oidc[0].name=Keycloak",
		"config.auth.providers.oidc[0].issuer_url=http://idp.internal/realms/main",
		"config.auth.providers.oidc[0].client_id=telescope",
		"config.auth.providers.oidc[0].scope=openid profile",
		"config.auth.providers.oidc[0].pkce_enabled=false",
		"config.auth.providers.oidc[0].redirect_uri=https://telescope.example.com/sso",
		"config.auth.providers.oidc[0].default_group=oidc-users",
		"config.auth.providers.oidc[0].username_claim=login",
		"config.auth.providers.oidc[0].allow_insecure_issuer=true",
		"config.auth.providers.oidc[0].required_claims.hd={example.com,example.org}",
		"config.auth.providers.oidc[0].icon=okta",
		"config.auth.providers.oidc[0].button_text=Company SSO",
		"config.auth.providers.oidc[0].groups_claim=groups",
		"config.auth.providers.oidc[0].group_mapping.idp-admins=admins",
		"config.auth.providers.oidc[1].slug=entra",
		"config.auth.providers.oidc[1].issuer_url=https://login.microsoftonline.com/t/v2.0",
		"config.auth.providers.oidc[1].client_id=cid2",
		"config.auth.force_auth_provider=oidc:entra",
		"config.auth.allowed_local_users={telescope}",
		"config.auth.local_login_path=rescue",
		"config.frontend.show_github_url=true",
		"config.datasources.kubernetes.workers.poller.mode=external",
		"config.datasources.kubernetes.kubeconfig.enabled=true",
		"config.datasources.kubernetes.kubeconfig.allowed_paths={/etc/telescope/kube/*.yaml}",
		"config.datasources.clickhouse.pool.max_open_conns=40",
		"config.datasources.clickhouse.pool.max_idle_conns=4",
		"config.datasources.clickhouse.pool.idle_timeout=5m",
		"config.datasources.clickhouse.log_queries=true",
		"config.datasources.starrocks.pool.max_open_conns=20",
		"config.datasources.starrocks.pool.max_idle_conns=1",
		"config.datasources.starrocks.pool.idle_timeout=30s",
		"database.pool.max_conns=32",
		"config.audit.log=true",
		"config.audit.cleaner.mode=disabled",
		"config.audit.deleted_retention_days=0",
		"config.audit.activity_retention_days=30",
		"config.audit.maintenance_retention_days=400",
		"config.mcp.enabled=false",
		"config.mcp.allowed_origins={https://inspector.example,http://localhost:6274}",
		"config.mcp.logs.default_rows=20",
		"config.mcp.logs.max_rows=200",
		"config.mcp.logs.default_bytes=16384",
		"config.mcp.logs.max_bytes=65536",
		"config.oauth.access_token_ttl=15m",
		"config.oauth.refresh_token_ttl=168h",
		"config.oauth.manage_max_ttl=48h",
		"config.oauth.client_documents.enabled=false",
		"config.oauth.client_documents.timeout=3s",
		"config.oauth.client_documents.max_bytes=8192",
		"config.oauth.client_documents.cache_ttl=1h",
		"config.oauth.client_documents.cache_entries=50",
		"config.oauth.client_documents.max_concurrent=2",
		"config.oauth.refresh_reuse_window=10s",
		"config.oauth.device_flow.enabled=true",
		"config.oauth.device_flow.max_ttl=24h",
		"config.privacy.client_ip=masked",
		"config.privacy.user_agent=false",
		"config.log.level=debug",
		"config.log.format=text",
	)
	cfg, err := Load(path)
	require.NoError(t, err)

	assert.True(t, cfg.HTTP.SecureCookies())
	assert.Equal(t, []string{"10.0.0.0/8"}, cfg.HTTP.TrustedProxies)
	assert.Equal(t, 5*time.Second, cfg.HTTP.ShutdownDelay)
	assert.Equal(t, []string{"'self'", "https://portal.example.com"}, cfg.HTTP.FrameAncestors)
	assert.Equal(t, []string{"https://portal.example.com"}, cfg.HTTP.CSRFTrustedOrigins)
	assert.Equal(t, "/etc/telescope-grpc-tls/tls.crt", cfg.GRPC.TLS.CertFile)
	assert.Equal(t, "/etc/telescope-grpc-tls/tls.key", cfg.GRPC.TLS.KeyFile)
	assert.Equal(t, 7, cfg.Limits.MaxSavedViewsPerUser)
	assert.Equal(t, "gh", cfg.Auth.Providers.GitHub.Secret)
	assert.Equal(t, []string{"acme"}, cfg.Auth.Providers.GitHub.Organizations)
	assert.Equal(t, "gh-users", cfg.Auth.Providers.GitHub.DefaultGroup)
	require.Len(t, cfg.Auth.Providers.OIDC, 2)
	assert.Equal(t, OIDCProviderConfig{
		Slug: "keycloak-prod", Name: "Keycloak", IssuerURL: "http://idp.internal/realms/main",
		ClientID: "telescope", ClientSecret: "kc", Scope: "openid profile", PKCEEnabled: new(bool),
		RedirectURI: "https://telescope.example.com/sso", DefaultGroup: "oidc-users",
		UsernameClaim: "login", AllowInsecureIssuer: true,
		Icon: "okta", ButtonText: "Company SSO",
		RequiredClaims: map[string][]string{"hd": {"example.com", "example.org"}},
		GroupsClaim:    "groups", GroupMapping: map[string]string{"idp-admins": "admins"},
	}, cfg.Auth.Providers.OIDC[0])
	assert.Equal(t, "en", cfg.Auth.Providers.OIDC[1].ClientSecret, "each entry reads the secret of its own slug")
	assert.True(t, cfg.Auth.Providers.OIDC[1].PKCE())
	assert.Equal(t, "oidc:entra", cfg.Auth.ForceAuthProvider)
	assert.Equal(t, "rescue", cfg.Auth.LocalLoginPath)
	assert.Equal(t, WorkerModeExternal, cfg.Datasources.Kubernetes.Workers.Poller.Mode)
	assert.True(t, cfg.Datasources.Kubernetes.Kubeconfig.IsEnabled())
	assert.Equal(t, []string{"/etc/telescope/kube/*.yaml"}, cfg.Datasources.Kubernetes.Kubeconfig.AllowedPaths)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 40, MaxIdleConns: 4, IdleTimeout: 5 * time.Minute}, cfg.Datasources.ClickHouse.Pool)
	assert.Equal(t, SourcePoolConfig{MaxOpenConns: 20, MaxIdleConns: 1, IdleTimeout: 30 * time.Second}, cfg.Datasources.StarRocks.Pool)
	assert.True(t, cfg.Datasources.ClickHouse.LogQueries)
	assert.Equal(t, 32, cfg.Database.Pool.MaxConns)
	assert.True(t, cfg.Audit.Log)
	assert.True(t, cfg.Audit.Cleaner.Disabled())
	assert.Equal(t, 0, *cfg.Audit.DeletedRetentionDays)
	assert.Equal(t, 30, *cfg.Audit.ActivityRetentionDays)
	assert.Equal(t, 400, *cfg.Audit.MaintenanceRetentionDays)
	assert.False(t, cfg.MCP.IsEnabled())
	assert.Equal(t, []string{"https://inspector.example", "http://localhost:6274"}, cfg.MCP.AllowedOrigins)
	assert.Equal(t, 20, *cfg.MCP.Logs.DefaultRows)
	assert.Equal(t, 200, *cfg.MCP.Logs.MaxRows)
	assert.Equal(t, 16384, *cfg.MCP.Logs.DefaultBytes)
	assert.Equal(t, 65536, *cfg.MCP.Logs.MaxBytes)
	assert.Equal(t, 15*time.Minute, cfg.OAuth.AccessTokenTTL)
	assert.Equal(t, 168*time.Hour, cfg.OAuth.RefreshTokenTTL)
	assert.Equal(t, 48*time.Hour, cfg.OAuth.ManageMaxTTL)
	assert.False(t, cfg.OAuth.ClientDocuments.IsEnabled())
	assert.Equal(t, 3*time.Second, cfg.OAuth.ClientDocuments.Timeout)
	assert.Equal(t, 8192, *cfg.OAuth.ClientDocuments.MaxBytes)
	assert.Equal(t, time.Hour, cfg.OAuth.ClientDocuments.CacheTTL)
	assert.Equal(t, 50, *cfg.OAuth.ClientDocuments.CacheEntries)
	assert.Equal(t, 2, *cfg.OAuth.ClientDocuments.MaxConcurrent)
	assert.Equal(t, 10*time.Second, *cfg.OAuth.RefreshReuseWindow)
	assert.True(t, cfg.OAuth.DeviceFlow.Enabled)
	assert.Equal(t, 24*time.Hour, cfg.OAuth.DeviceFlow.MaxTTL)
	assert.Equal(t, ClientIPMasked, cfg.Privacy.ClientIP)
	assert.False(t, *cfg.Privacy.UserAgent)
	assert.Equal(t, "debug", cfg.Log.Level)
	assert.Equal(t, LogFormatText, cfg.Log.Format)
}

func helmTemplate(t *testing.T, sets ...string) (string, error) {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	args := []string{"template", "t", "../../../helm"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	out, err := exec.Command(helm, args...).CombinedOutput()
	return string(out), err
}

func TestHelmChart_UnknownKeyFails(t *testing.T) {
	for _, set := range []string{
		"config.privcy.client_ip=none",
		"config.privacy.clientip=none",
		"config.log.level=verbose",
		"grpc.tls.secretname=grpc-cert",
		"grpc.tls.cert_file=/tls.crt",
		"replica=2",
		"ops.servicemonitor.enabled=true",
		"database.sslMode=disable",
		"database.pool.maxConns=10",
		"config.datasources.clickhouse.pool.max_open_conns=0",
		"config.datasources.clickhouse.max_open_conns=10",
		"config.datasources.starrocks.log_queries=true",
		"podDisruptionBudget.minavailable=1",
		"initContainers.migrations.enable=false",
		"inCluster.enable=true",
		"automountServiceAccountToken=true",
	} {
		out, err := helmTemplate(t, set)
		require.Error(t, err, set)
		assert.Contains(t, out, "schema", set)
	}
}

func TestHelmChart_KnownKeysRender(t *testing.T) {
	_, err := helmTemplate(t,
		"grpc.tls.secretName=grpc-cert",
		"ops.serviceMonitor.enabled=true",
		"ops.serviceMonitor.labels.release=prom",
		"podDisruptionBudget.enabled=true",
		"podDisruptionBudget.minAvailable=50%",
		"resources.limits.cpu=1",
		"securityContext.runAsUser=2000",
		"podSecurityContext.supplementalGroups={3000}",
		"initContainers.migrations.resources.limits.cpu=200m",
		"terminationGracePeriodSeconds=60",
		"global.imageRegistry=example.com",
	)
	require.NoError(t, err)
}

func budgetOf(t *testing.T, out string) string {
	t.Helper()
	const mark = "# Source: telescope/templates/poddisruptionbudget.yaml"
	i := strings.Index(out, mark)
	require.GreaterOrEqual(t, i, 0, "the chart rendered no PodDisruptionBudget")
	doc := out[i:]
	if end := strings.Index(doc, "\n---"); end >= 0 {
		doc = doc[:end]
	}
	return doc
}

func TestHelmChart_PodDisruptionBudgetTakesOneBound(t *testing.T) {
	out, err := helmTemplate(t, "podDisruptionBudget.enabled=true")
	require.NoError(t, err)
	assert.Contains(t, budgetOf(t, out), "minAvailable: 1")
	assert.NotContains(t, budgetOf(t, out), "maxUnavailable")

	out, err = helmTemplate(t, "podDisruptionBudget.enabled=true", "podDisruptionBudget.maxUnavailable=0")
	require.NoError(t, err)
	assert.Contains(t, budgetOf(t, out), "maxUnavailable: 0", "zero is a value, not an unset field")
	assert.NotContains(t, budgetOf(t, out), "minAvailable", "Kubernetes refuses a budget with both")

	out, err = helmTemplate(t, "podDisruptionBudget.enabled=true", "podDisruptionBudget.maxUnavailable=25%")
	require.NoError(t, err)
	assert.Contains(t, budgetOf(t, out), "maxUnavailable: 25%")

	for _, bad := range []string{"", "abc", "-1"} {
		out, err = helmTemplate(t, "podDisruptionBudget.enabled=true", "podDisruptionBudget.maxUnavailable="+bad)
		require.Error(t, err, "%q", bad)
		assert.Contains(t, out, "schema", "%q", bad)
	}
}

func TestHelmChart_InClusterGivesTheRightsOnlyWhenEnabled(t *testing.T) {
	out, err := helmTemplate(t)
	require.NoError(t, err)
	assert.Contains(t, out, "automountServiceAccountToken: false")
	assert.NotContains(t, out, "serviceAccountName")
	assert.NotContains(t, out, "kind: ServiceAccount")
	assert.NotContains(t, out, "kind: ClusterRole")

	out, err = helmTemplate(t, "inCluster.enabled=true")
	require.NoError(t, err)
	assert.Contains(t, out, "automountServiceAccountToken: true")
	assert.Contains(t, out, "serviceAccountName: t-telescope")
	assert.Contains(t, out, "kind: ServiceAccount")
	assert.Contains(t, out, "kind: ClusterRoleBinding")
	assert.Contains(t, out, `resources: ["pods", "namespaces"]
    verbs: ["list", "watch"]`)
	assert.Contains(t, out, `resources: ["pods/log"]
    verbs: ["get"]`)
	assert.NotContains(t, out, `"secrets"`)
}

func chartConfigLeaves(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../../../helm/values.schema.json")
	if err != nil {
		t.Skipf("no helm/ directory in this tree: %v", err)
	}
	var schema map[string]any
	require.NoError(t, json.Unmarshal(data, &schema))
	definitions, _ := schema["definitions"].(map[string]any)

	var leaves []string
	var walk func(path string, node map[string]any)
	walk = func(path string, node map[string]any) {
		if ref, ok := node["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/definitions/")
			target, ok := definitions[name].(map[string]any)
			require.True(t, ok, "%s: $ref %s names no definition", path, ref)
			node = target
		}
		if properties, ok := node["properties"].(map[string]any); ok {
			for name, child := range properties {
				walk(schemaPath(path, name), child.(map[string]any))
			}
			return
		}
		if items, ok := node["items"].(map[string]any); ok {
			if _, ok := items["properties"]; ok {
				walk(path+"[]", items)
				return
			}
		}
		leaves = append(leaves, path)
	}
	config := schema["properties"].(map[string]any)["config"].(map[string]any)
	walk("", config)
	sort.Strings(leaves)
	return leaves
}

var chartSetsTheseItself = map[string]string{
	"http.addr":                           "listenPort",
	"grpc.addr":                           "grpc.port",
	"grpc.tls.cert_file":                  "the Secret named in grpc.tls.secretName",
	"grpc.tls.key_file":                   "the Secret named in grpc.tls.secretName",
	"grpc.public_url":                     "grpc.publicUrl",
	"grpc.allow_insecure_public_url":      "grpc.allowInsecurePublicUrl",
	"ops.addr":                            "ops.enabled and ops.port",
	"database.host":                       "database.host, at the top level of the values",
	"database.port":                       "database.port, at the top level of the values",
	"database.user":                       "database.user, at the top level of the values",
	"database.name":                       "database.name, at the top level of the values",
	"database.sslmode":                    "database.sslmode, at the top level of the values",
	"database.pool.max_conns":             "database.pool.max_conns, at the top level of the values",
	"encryption.local.key":                "TELESCOPE_ENCRYPTION_KEY from the Secret named in secretName",
	"auth.providers.github.secret":        "GITHUB_SECRET from the Secret named in secretName",
	"auth.providers.oidc[].client_secret": "OIDC_<SLUG>_CLIENT_SECRET from the Secret named in secretName",
}

var chartKeepsTheseRemovedKeys = map[string]string{
	"http.cookie_secure": "the chart names the key to fail with a message that says what replaced it",
}

func TestHelmChart_HasEveryKeyOfTheConfigSchema(t *testing.T) {
	chart := chartConfigLeaves(t)
	server := schemaLeaves(t)
	require.Greater(t, len(chart), 50, "the walk of helm/values.schema.json found too few keys to be right")
	require.Greater(t, len(server), len(chart), "the walk of config.schema.json found too few keys to be right")

	for _, key := range server {
		_, own := chartSetsTheseItself[key]
		inChart := slices.Contains(chart, key)
		switch {
		case own && inChart:
			t.Errorf("%s is under config.* of the chart and also in the list of keys the chart sets itself: keep one", key)
		case !own && !inChart:
			t.Errorf("%s is in config.schema.json and not in helm/values.schema.json: add it to the chart "+
				"(values.yaml, values.schema.json, templates/configmap.yaml), or to chartSetsTheseItself with what sets it", key)
		}
	}
	for _, key := range chart {
		if _, removed := chartKeepsTheseRemovedKeys[key]; removed {
			continue
		}
		assert.Contains(t, server, key, "config.%s is in helm/values.schema.json and the server has no such key", key)
	}
	for key := range chartSetsTheseItself {
		assert.Contains(t, server, key, "chartSetsTheseItself names %s, which the server no longer has", key)
	}
}
