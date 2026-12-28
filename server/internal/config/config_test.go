package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testEncryptionKey = "3q2+796tvu/erb7v3q2+796tvu/erb7v3q2+796tvu8="

const testEncryptionSection = `
encryption:
  provider: local
  local:
    key: ` + testEncryptionKey + "\n"

func writeYAML(t *testing.T, body string) string {
	t.Helper()
	if !strings.Contains(body, "\nencryption:") {
		body += testEncryptionSection
	}
	return writeRawYAML(t, body)
}

func writeRawYAML(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestLoad_HappyPath_Postgres(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: telescope
  name: telescope_dev
  sslmode: disable
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, ":9899", cfg.HTTP.Addr)
	assert.False(t, cfg.HTTP.SecureCookies())
	assert.Equal(t, "localhost", cfg.Database.Host)
	assert.Equal(t, 5432, cfg.Database.Port)
}

func TestLoad_EnvTags(t *testing.T) {
	t.Setenv("TCFG_TEST_SECRET", "s3cret-from-env")
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: cid
      secret: !env TCFG_TEST_SECRET
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "s3cret-from-env", cfg.Auth.Providers.GitHub.Secret)

	path = writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: cid
      secret: !env TCFG_TEST_UNSET_VAR
`)
	_, err = Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth.providers.github.secret is required")
}

func TestLoad_Limits(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
limits:
  max_saved_views_per_user: 25
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, 25, cfg.Limits.MaxSavedViewsPerUser)
}

func TestLoad_TailRecheck(t *testing.T) {
	base := `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`
	cfg, err := Load(writeYAML(t, base))
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.Tail.Recheck)
	assert.Equal(t, 10*time.Second, cfg.Tail.LookbackWindow())

	cfg, err = Load(writeYAML(t, base+"tail:\n  recheck: 5s\n"))
	require.NoError(t, err)
	assert.Equal(t, 5*time.Second, cfg.Tail.Recheck)

	for _, v := range []string{"500ms", "2m"} {
		_, err = Load(writeYAML(t, base+"tail:\n  recheck: "+v+"\n"))
		require.ErrorContains(t, err, "tail.recheck must be between 1s and 1m0s", v)
	}
}

func TestLoad_RejectsUnknownKeys(t *testing.T) {
	path := writeYAML(t, `
http:
  adress: ":9899"   # typo
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http.adress: unknown key")
}

func TestLoad_MinimalDatabaseConfig(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":1"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "localhost", cfg.Database.Host)
}

func TestLoad_EmptyDatabaseBlockRejected(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":1"
database: {}
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database.host")
}

func TestLoad_ValidatesPostgresFields(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "missing http.addr",
			yaml: `
http: {}
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`,
			want: "http.addr",
		},
		{
			name: "missing postgres.host",
			yaml: `
http:
  addr: ":1"
database:
  port: 5432
  user: u
  name: n
  sslmode: disable
`,
			want: "database.host",
		},
		{
			name: "zero postgres.port",
			yaml: `
http:
  addr: ":1"
database:
  host: h
  port: 0
  user: u
  name: n
  sslmode: disable
`,
			want: "database.port",
		},
		{
			name: "missing postgres.sslmode",
			yaml: `
http:
  addr: ":1"
database:
  host: h
  port: 5
  user: u
  name: n
`,
			want: "database.sslmode",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeYAML(t, tc.yaml)
			_, err := Load(path)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_EmptyPathAndUnsetEnv(t *testing.T) {
	t.Setenv("TELESCOPE_CONFIG_FILE", "")
	_, err := Load("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "TELESCOPE_CONFIG_FILE")
}

func TestLoad_FallsBackToEnv(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":1234"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
	t.Setenv("TELESCOPE_CONFIG_FILE", path)
	cfg, err := Load("")
	require.NoError(t, err)
	assert.Equal(t, ":1234", cfg.HTTP.Addr)
}

func TestLoad_GitHubAuth_HappyPath(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: abc123
      secret: shh
      organizations:
        - acme
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.True(t, cfg.Auth.Providers.GitHub.Enabled)
	assert.Equal(t, "abc123", cfg.Auth.Providers.GitHub.ClientID)
	assert.Equal(t, "shh", cfg.Auth.Providers.GitHub.Secret)
	assert.Equal(t, []string{"acme"}, cfg.Auth.Providers.GitHub.Organizations)
	assert.Equal(t, "", cfg.Auth.ForceAuthProvider)
}

func TestLoad_GitHubAuth_EnabledRequiresSecret(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: abc123
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth.providers.github.secret")
}

func TestLoad_GitHubAuth_EnabledRequiresClientID(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      secret: shh
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth.providers.github.client_id")
}

func TestLoad_GitHubAuth_DefaultGroupAccepted(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: cid
      secret: shh
      default_group: developers
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "developers", cfg.Auth.Providers.GitHub.DefaultGroup)
}

func TestLoad_GitHubAuth_DefaultGroupRejectsBadName(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: false
      default_group: " developers"
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth.providers.github.default_group")
	assert.Contains(t, err.Error(), "group slug")
}

func TestLoad_GitHubAuth_DefaultGroupIsASlugNotAName(t *testing.T) {
	for _, bad := range []string{"Developers", "dev_team", "Dev Team", "1devs"} {
		path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: false
      default_group: "`+bad+`"
`)
		_, err := Load(path)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "auth.providers.github.default_group is a group slug", bad)
	}
}

func TestLoad_GitHubAuth_ForceWithoutEnabled(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  force_auth_provider: github
  providers:
    github:
      enabled: false
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "force_auth_provider")
}

func TestLoad_GitHubAuth_ForceUnknownProvider(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  force_auth_provider: nosuchprovider
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "force_auth_provider")
}

func TestLoad_GitHubAuth_WithoutPublicBaseURLFallsBackToTheBindAddress(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: abc123
      secret: shh
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.False(t, cfg.HTTP.SecureCookies())
}

func TestSecureCookies_FollowPublicBaseURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://app.example.com":           true,
		"https://app.example.com/telescope": true,
		"http://app.example.com":            false,
		"":                                  false,
	} {
		assert.Equal(t, want, HTTPConfig{PublicBaseURL: raw}.SecureCookies(), raw)
	}
}

func TestLoad_CookieSecureIsRemoved(t *testing.T) {
	for _, v := range []string{"true", "false"} {
		path := writeYAML(t, `
http:
  addr: ":9899"
  cookie_secure: `+v+`
  public_base_url: https://app.example.com
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
		_, err := Load(path)
		require.Error(t, err, v)
		assert.Contains(t, err.Error(), "http.cookie_secure has been removed", v)
		assert.Contains(t, err.Error(), "http.public_base_url", v)
	}
}

func TestLoad_UnknownKeyIsAnError(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
  no_such_key: 1
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no_such_key")
}

func TestLoad_GitHubAuth_PublicBaseURL_HappyPath(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
  public_base_url: https://app.example.com
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
auth:
  providers:
    github:
      enabled: true
      client_id: abc123
      secret: shh
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "https://app.example.com", cfg.HTTP.PublicBaseURL)
}

func TestLoad_PublicBaseURL_RejectsInvalidShapes(t *testing.T) {
	cases := []struct {
		name string
		val  string
		want string
	}{
		{"non-http scheme", "ftp://example.com", "scheme"},
		{"missing host", "https://", "host"},
		{"has query", "https://example.com?x=1", "query"},
		{"has traversal in path", "https://example.com/a/../b", "path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeYAML(t, `
http:
  addr: ":9899"
  public_base_url: "`+tc.val+`"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
			_, err := Load(path)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "public_base_url")
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

const baseYAMLForEncryption = `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`

func TestLoad_Encryption_LocalHappyPath(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
  local:
    key: `+testEncryptionKey+"\n")
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "local", cfg.Encryption.Provider)
	assert.Equal(t, testEncryptionKey, cfg.Encryption.Local.Key.RevealString())
}

func TestLoad_Encryption_KeyFromEnvTag(t *testing.T) {
	t.Setenv("TCFG_TEST_ENCRYPTION_KEY", testEncryptionKey)
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
  local:
    key: !env TCFG_TEST_ENCRYPTION_KEY
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, testEncryptionKey, cfg.Encryption.Local.Key.RevealString())
}

func TestLoad_Encryption_MissingSectionRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption.provider is required")
	assert.Contains(t, err.Error(), "telescope secrets generate-key")
	assert.Contains(t, err.Error(), "TELESCOPE_ENCRYPTION_KEY")
}

func TestLoad_Encryption_EmptySectionRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+"\nencryption: {}\n")
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption.provider is required")
}

func TestLoad_Encryption_UnknownProviderRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: azure_kms
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "azure_kms")
	assert.Contains(t, err.Error(), "supported providers: local")
}

func TestLoad_Encryption_MissingKeyRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption.local.key is required")
	assert.Contains(t, err.Error(), "telescope secrets generate-key")
}

func TestLoad_Encryption_UnsetEnvKeyRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
  local:
    key: !env TCFG_TEST_ENCRYPTION_KEY_UNSET
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption.local.key is required")
}

func TestLoad_Encryption_MalformedKeyRejected(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want string
	}{
		{"not base64", "!!!not-base64!!!", "not valid base64"},
		{"too short", "c2hvcnQ=", "expected exactly 32"},
		{"too long", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWYwMTIzNDU2Nzg5YWJjZGVm", "expected exactly 32"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
  local:
    key: "`+tc.key+"\"\n")
			_, err := Load(path)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "encryption.local.key")
			assert.Contains(t, err.Error(), tc.want)
			assert.NotContains(t, err.Error(), tc.key)
		})
	}
}

func TestLoad_Encryption_UnknownSubKeyRejected(t *testing.T) {
	path := writeRawYAML(t, baseYAMLForEncryption+`
encryption:
  provider: local
  local:
    keyy: `+testEncryptionKey+"\n")
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encryption.local.keyy: unknown key; did you mean encryption.local.key?")
}

func TestBuildDSN_EscapesPassword(t *testing.T) {
	c := Config{
		HTTP: HTTPConfig{Addr: ":1"},
		Database: DatabaseConfig{
			Host: "h", Port: 5432, User: "u", Name: "db", SSLMode: "disable",
		},
	}
	cases := []string{
		"plain",
		"with@at",
		"with:colon",
		"with/slash",
		"with space",
		"unicodè-pässwørd-🔐",
	}
	for _, p := range cases {
		t.Run(p, func(t *testing.T) {
			dsn := c.BuildDSN(p)
			u, err := url.Parse(dsn)
			require.NoError(t, err)
			gotPwd, _ := u.User.Password()
			assert.Equal(t, p, gotPwd, "password should round-trip exactly")
			assert.Equal(t, "u", u.User.Username())
			assert.Equal(t, "h:5432", u.Host)
			assert.Equal(t, "/db", u.Path)
			assert.Equal(t, "disable", u.Query().Get("sslmode"))
		})
	}
}

func basePathYAML(t *testing.T, extra string) string {
	t.Helper()
	return writeYAML(t, `
http:
  addr: ":9899"
`+extra+`
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
}

func TestBasePath_RootByDefault(t *testing.T) {
	cfg, err := Load(basePathYAML(t, ""))
	require.NoError(t, err)
	assert.Equal(t, "", cfg.BasePath())
}

func TestBasePath_FromPublicBaseURL(t *testing.T) {
	cfg, err := Load(basePathYAML(t, `  public_base_url: "https://example.com/telescope"`))
	require.NoError(t, err)
	assert.Equal(t, "/telescope", cfg.BasePath())
}

func TestBasePath_PublicBaseURLTrailingSlashIsRoot(t *testing.T) {
	cfg, err := Load(basePathYAML(t, `  public_base_url: "https://example.com/"`))
	require.NoError(t, err)
	assert.Equal(t, "", cfg.BasePath())
}

func TestBasePath_LegacyFrontendBaseURLStillWorks(t *testing.T) {
	cfg, err := Load(basePathYAML(t, `
frontend:
  base_url: "/telescope"`))
	require.NoError(t, err)
	assert.Equal(t, "/telescope", cfg.BasePath(),
		"configs written against the Python server must keep working")
}

func TestBasePath_PublicBaseURLWinsWhenBothAgree(t *testing.T) {
	cfg, err := Load(basePathYAML(t, `  public_base_url: "https://example.com/telescope"
frontend:
  base_url: "/telescope"`))
	require.NoError(t, err)
	assert.Equal(t, "/telescope", cfg.BasePath())
}

func TestBasePath_ConflictingValuesRejected(t *testing.T) {
	_, err := Load(basePathYAML(t, `  public_base_url: "https://example.com/telescope"
frontend:
  base_url: "/other"`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disagrees")
}

func TestBasePath_LegacyFrontendBaseURLValidated(t *testing.T) {
	_, err := Load(basePathYAML(t, `
frontend:
  base_url: "telescope"`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "frontend.base_url")
}

// A `settings:` block under a worker was accepted and then never decoded by
// anything, so an operator could set the poller's reconcile interval, restart,
// and watch it keep reconciling every 30 seconds with nothing to say why.
func TestLoad_RejectsWorkerSettingsNothingReads(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
datasources:
  kubernetes:
    workers:
      poller:
        mode: in-process
        settings:
          reconcile_interval: 5s
`)
	_, err := Load(path)
	require.Error(t, err, "a setting no worker reads must not load quietly")
	assert.Contains(t, err.Error(), "datasources.kubernetes.workers.poller.settings: unknown key")
}

func TestLoad_AcceptsWorkerMode(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
datasources:
  kubernetes:
    workers:
      poller:
        mode: external
`)
	cfg, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, WorkerModeExternal, cfg.Datasources.Kubernetes.Workers.Poller.Mode)
}

const grpcTestBase = `
http:
  addr: ":9899"
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`

func TestLoad_GRPC_DefaultAddr(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase))
	require.NoError(t, err)
	assert.Equal(t, DefaultGRPCAddr, cfg.GRPC.ListenAddr())
	assert.False(t, cfg.GRPC.TLSEnabled())
}

func TestLoad_GRPC_EmptyAddrDisables(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase+"grpc:\n  addr: \"\"\n"))
	require.NoError(t, err)
	assert.Equal(t, "", cfg.GRPC.ListenAddr())
}

func TestLoad_GRPC_TLSNeedsBothFiles(t *testing.T) {
	_, err := Load(writeYAML(t, grpcTestBase+"grpc:\n  tls:\n    cert_file: /tmp/cert.pem\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be set together")

	cfg, err := Load(writeYAML(t, grpcTestBase+"grpc:\n  tls:\n    cert_file: /c.pem\n    key_file: /k.pem\n"))
	require.NoError(t, err)
	assert.True(t, cfg.GRPC.TLSEnabled())
}

func TestLoad_GRPC_AddrMustDifferFromHTTP(t *testing.T) {
	_, err := Load(writeYAML(t, grpcTestBase+"grpc:\n  addr: \":9899\"\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "same as http.addr")
}

func TestHTTPConfig_FrameAncestors(t *testing.T) {
	ok := [][]string{
		nil,
		{"'self'"},
		{"https://app.example.com"},
		{"https://app.example.com:8443", "http://localhost:3000", "'self'"},
		{"https://[::1]:8443"},
	}
	for _, v := range ok {
		assert.NoError(t, HTTPConfig{FrameAncestors: v}.validateFrameAncestors(), "%v", v)
	}
	bad := []string{
		"",
		"self",
		"'none'",
		"*",
		"app.example.com",
		"https://app.example.com/",
		"https://app.example.com/path",
		"https://app.example.com?x=1",
		"https://app.example.com#x",
		"https://user@app.example.com",
		"https://a.example.com https://b.example.com",
		"https://a.example.com;script-src *",
		"https://a.example.com,https://b.example.com",
		"https://",
		"mailto:x@example.com",
	}
	for _, v := range bad {
		err := HTTPConfig{FrameAncestors: []string{v}}.validateFrameAncestors()
		assert.Error(t, err, v)
	}
}

func TestLoad_FrameAncestorsAreValidated(t *testing.T) {
	path := writeYAML(t, `
http:
  addr: ":9899"
  frame_ancestors: ["https://a.example.com;script-src *"]
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
	_, err := Load(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "http.frame_ancestors")
}

func TestLoad_CSRFTrustedOriginsAreValidated(t *testing.T) {
	for origin, ok := range map[string]bool{
		"https://portal.example.com":      true,
		"http://localhost:5174":           true,
		"https://portal.example.com/":     false,
		"https://portal.example.com/path": false,
		"https://*.example.com":           false,
		"portal.example.com":              false,
		"ftp://portal.example.com":        false,
		"https://user@portal.example.com": false,
		"":                                false,
	} {
		path := writeYAML(t, `
http:
  addr: ":9899"
  csrf_trusted_origins: ["`+origin+`"]
database:
  host: localhost
  port: 5432
  user: u
  name: n
  sslmode: disable
`)
		_, err := Load(path)
		if ok {
			assert.NoError(t, err, origin)
			continue
		}
		require.Error(t, err, origin)
		assert.Contains(t, err.Error(), "http.csrf_trusted_origins")
	}
}

func TestLoad_KubeconfigDefaults(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase))
	require.NoError(t, err)
	k := cfg.Datasources.Kubernetes.Kubeconfig
	assert.True(t, k.IsEnabled(), "the binary keeps the kubeconfig mode on")
	assert.Equal(t, []string{"~/.kube/config"}, k.AllowedPaths)
}

func TestLoad_KubeconfigSwitchAndMasks(t *testing.T) {
	cfg, err := Load(writeYAML(t, grpcTestBase+`
datasources:
  kubernetes:
    kubeconfig:
      enabled: false
      allowed_paths: []
`))
	require.NoError(t, err)
	k := cfg.Datasources.Kubernetes.Kubeconfig
	assert.False(t, k.IsEnabled())
	assert.Empty(t, k.AllowedPaths, "an explicit empty list allows no path, it is not the default")

	cfg, err = Load(writeYAML(t, grpcTestBase+`
datasources:
  kubernetes:
    kubeconfig:
      allowed_paths: ["/etc/telescope/kube/*.yaml", "~/.kube/config"]
`))
	require.NoError(t, err)
	assert.Equal(t, []string{"/etc/telescope/kube/*.yaml", "~/.kube/config"}, cfg.Datasources.Kubernetes.Kubeconfig.AllowedPaths)
}

func TestLoad_KubeconfigMasksMustBeAbsoluteAndValid(t *testing.T) {
	for mask, want := range map[string]string{
		"kube/config": "must be absolute or start with ~/",
		"~bob/config": "must be absolute or start with ~/",
		"/etc/[kube":  "is not a valid mask",
	} {
		_, err := Load(writeYAML(t, grpcTestBase+`
datasources:
  kubernetes:
    kubeconfig:
      allowed_paths: ["`+mask+`"]
`))
		require.Error(t, err, mask)
		assert.Contains(t, err.Error(), want, mask)
	}
}

func TestLoad_TailLookback(t *testing.T) {
	cfg, err := Load(writeYAML(t, minimalDatabase+"tail:\n  lookback: 0s\n"))
	require.NoError(t, err)
	assert.Zero(t, cfg.Tail.LookbackWindow(), "0 turns it off")

	_, err = Load(writeYAML(t, minimalDatabase+"tail:\n  lookback: 2m\n"))
	require.ErrorContains(t, err, "tail.lookback must be between 0 and 1m0s, got 2m0s")
}
