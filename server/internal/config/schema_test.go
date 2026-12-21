package config

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/iamtelescope/telescope/internal/crypto"
)

const schemaMinimalConfig = `
http:
  addr: ":9898"
database:
  host: localhost
  port: 5432
  user: telescope
  name: telescope
  sslmode: disable
encryption:
  provider: local
  local:
    key: ` + testEncryptionKey + "\n"

func schemaKinds(t *testing.T) map[string]string {
	t.Helper()
	root, err := loadSchema()
	require.NoError(t, err)
	kinds := map[string]string{}
	var walk func(path string, n *schemaNode)
	walk = func(path string, n *schemaNode) {
		switch {
		case n.Type == schemaTypeObject && n.AdditionalProperties.Node != nil:
			kinds[path] = "map"
			walk(path+".*", n.AdditionalProperties.Node)
		case n.Type == schemaTypeObject:
			if path != "" {
				kinds[path] = "object"
			}
			for name, child := range n.Properties {
				walk(schemaPath(path, name), child)
			}
		case n.Type == schemaTypeArray:
			kinds[path] = "array"
			walk(path+"[]", n.Items)
		case n.Type == schemaTypeString && n.Format == schemaFormatDuration:
			kinds[path] = "duration"
		default:
			kinds[path] = n.Type
		}
	}
	walk("", root)
	return kinds
}

func structKinds(t *testing.T) map[string]string {
	t.Helper()
	kinds := map[string]string{}
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch {
		case typ == reflect.TypeFor[time.Duration]():
			kinds[path] = "duration"
		case typ == reflect.TypeFor[crypto.Secret]():
			kinds[path] = "string"
		case typ.Kind() == reflect.Struct:
			if path != "" {
				kinds[path] = "object"
			}
			for i := range typ.NumField() {
				field := typ.Field(i)
				name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
				require.NotEmpty(t, name, "%s.%s has no yaml tag", typ.Name(), field.Name)
				walk(schemaPath(path, name), field.Type)
			}
		case typ.Kind() == reflect.Slice:
			kinds[path] = "array"
			walk(path+"[]", typ.Elem())
		case typ.Kind() == reflect.Map:
			require.Equal(t, reflect.String, typ.Key().Kind(), "%s: the key of a map is a string", path)
			kinds[path] = "map"
			walk(path+".*", typ.Elem())
		case typ.Kind() == reflect.String:
			kinds[path] = "string"
		case typ.Kind() == reflect.Bool:
			kinds[path] = "boolean"
		case typ.Kind() == reflect.Int:
			kinds[path] = "integer"
		default:
			t.Fatalf("%s: the schema test does not know the type %s", path, typ)
		}
	}
	walk("", reflect.TypeFor[Config]())
	return kinds
}

func TestSchema_HasTheKeysAndTypesOfTheConfig(t *testing.T) {
	assert.Equal(t, structKinds(t), schemaKinds(t),
		"config.schema.json and the Config struct must name the same keys with the same types; change the two together")
}

func TestSchema_EveryKeyIsDescribed(t *testing.T) {
	root, err := loadSchema()
	require.NoError(t, err)
	var walk func(path string, n *schemaNode)
	walk = func(path string, n *schemaNode) {
		assert.NotEmpty(t, strings.TrimSpace(n.Description), "%s has no description", path)
		for name, child := range n.Properties {
			walk(schemaPath(path, name), child)
		}
		if n.AdditionalProperties != nil && n.AdditionalProperties.Node != nil {
			walk(path+".*", n.AdditionalProperties.Node)
		}
		if n.Items != nil {
			walk(path+"[]", n.Items)
		}
	}
	walk("config", root)
}

func configValue(t *testing.T, cfg Config, path string) reflect.Value {
	t.Helper()
	v := reflect.ValueOf(cfg)
	for _, key := range strings.Split(path, ".") {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}
			}
			v = v.Elem()
		}
		found := false
		for i := range v.NumField() {
			name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
			if name == key {
				v, found = v.Field(i), true
				break
			}
		}
		require.True(t, found, "%s is not in the Config struct", path)
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

var readThroughAMethod = map[string]func(Config) any{
	"grpc.addr":                      func(c Config) any { return c.GRPC.ListenAddr() },
	"mcp.enabled":                    func(c Config) any { return c.MCP.IsEnabled() },
	"oauth.client_documents.enabled": func(c Config) any { return c.OAuth.ClientDocuments.IsEnabled() },
}

func TestSchema_DefaultsAreWhatTheServerApplies(t *testing.T) {
	cfg, err := Load(writeRawYAML(t, schemaMinimalConfig))
	require.NoError(t, err)

	var given map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(schemaMinimalConfig), &given))
	isGiven := func(path string) bool {
		var at any = given
		for _, key := range strings.Split(path, ".") {
			m, ok := at.(map[string]any)
			if !ok {
				return false
			}
			if at, ok = m[key]; !ok {
				return false
			}
		}
		return true
	}

	root, err := loadSchema()
	require.NoError(t, err)
	var walk func(path string, n *schemaNode)
	walk = func(path string, n *schemaNode) {
		if n.Deprecated {
			return
		}
		if n.Type == schemaTypeObject && n.AdditionalProperties.Node == nil {
			for name, child := range n.Properties {
				walk(schemaPath(path, name), child)
			}
			return
		}
		if isGiven(path) {
			assert.Nil(t, n.Default, "%s: a key that every config must give has no default", path)
			return
		}
		got := configValue(t, cfg, path)
		if read, ok := readThroughAMethod[path]; ok {
			got = reflect.ValueOf(read(cfg))
		}
		if n.Default == nil {
			assert.True(t, !got.IsValid() || got.IsZero(),
				"%s: the server gives it %v when the config does not, and the schema names no default", path, got)
			return
		}
		require.True(t, got.IsValid(), "%s: the schema names a default, and the server leaves the key unset", path)
		switch want := n.Default.(type) {
		case string:
			if n.Format == schemaFormatDuration {
				d, err := time.ParseDuration(want)
				require.NoError(t, err, path)
				assert.Equal(t, d, got.Interface(), path)
				return
			}
			assert.Equal(t, want, got.String(), path)
		case bool:
			assert.Equal(t, want, got.Bool(), path)
		case float64:
			assert.Equal(t, int64(want), got.Int(), path)
		case []any:
			require.Equal(t, reflect.Slice, got.Kind(), path)
			items := make([]any, got.Len())
			for i := range items {
				items[i] = got.Index(i).Interface()
			}
			assert.Equal(t, want, items, path)
		default:
			t.Fatalf("%s: the test does not know a default of type %T", path, want)
		}
	}
	walk("", root)
}

func referenceSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(SchemaJSON(), &schema))
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	require.NoError(t, err, "config.schema.json is not a valid JSON Schema, or a default does not match its own key")
	return resolved
}

func TestSchema_TheServerAndAReferenceValidatorAgree(t *testing.T) {
	reference := referenceSchema(t)
	edit := func(old, replacement string) string {
		require.Contains(t, schemaMinimalConfig, old)
		return strings.Replace(schemaMinimalConfig, old, replacement, 1)
	}
	documents := map[string]string{
		"minimal":                   schemaMinimalConfig,
		"empty file":                "",
		"only a comment":            "# nothing\n",
		"a list at the top":         "- a\n- b\n",
		"unknown top key":           schemaMinimalConfig + "metrics:\n  addr: ':1'\n",
		"unknown nested key":        edit(`addr: ":9898"`, `adress: ":9898"`),
		"missing required":          edit("  sslmode: disable\n", ""),
		"empty required string":     edit("host: localhost", `host: ""`),
		"string for a number":       edit("port: 5432", `port: "5432"`),
		"number for a string":       edit("host: localhost", "host: 5"),
		"float for an integer":      edit("port: 5432", "port: 54.32"),
		"port out of range":         edit("port: 5432", "port: 70000"),
		"port zero":                 edit("port: 5432", "port: 0"),
		"unknown provider":          edit("provider: local", "provider: vault"),
		"a section with no value":   schemaMinimalConfig + "auth:\n",
		"a key with no value":       schemaMinimalConfig + "auth:\n  allowed_local_users:\n",
		"a scalar for a section":    schemaMinimalConfig + "auth: yes\n",
		"a scalar for a list":       schemaMinimalConfig + "http2: 1\n",
		"list of strings":           edit(`addr: ":9898"`, "addr: \":9898\"\n  trusted_proxies: [10.0.0.0/8, 192.168.1.1]"),
		"list with a number":        edit(`addr: ":9898"`, "addr: \":9898\"\n  trusted_proxies: [10]"),
		"list with an empty string": edit(`addr: ":9898"`, "addr: \":9898\"\n  trusted_proxies: ['']"),
		"duration":                  edit(`addr: ":9898"`, "addr: \":9898\"\n  shutdown_delay: 1m30s"),
		"duration zero":             edit(`addr: ":9898"`, "addr: \":9898\"\n  shutdown_delay: '0'"),
		"duration without a unit":   edit(`addr: ":9898"`, "addr: \":9898\"\n  shutdown_delay: '10'"),
		"duration as a number":      edit(`addr: ":9898"`, "addr: \":9898\"\n  shutdown_delay: 10"),
		"negative duration":         edit(`addr: ":9898"`, "addr: \":9898\"\n  shutdown_delay: -5s"),
		"enum":                      schemaMinimalConfig + "log:\n  level: debug\n  format: text\n",
		"enum in another case":      schemaMinimalConfig + "log:\n  level: DEBUG\n",
		"boolean":                   schemaMinimalConfig + "mcp:\n  enabled: false\n",
		"string for a boolean":      schemaMinimalConfig + "mcp:\n  enabled: 'false'\n",
		"integer below its range":   schemaMinimalConfig + "mcp:\n  logs:\n    max_rows: 0\n",
		"integer above its range":   schemaMinimalConfig + "mcp:\n  logs:\n    max_rows: 10001\n",
		"negative integer":          schemaMinimalConfig + "audit:\n  deleted_retention_days: -1\n",
		"oidc entry":                schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      - slug: kc\n        issuer_url: https://idp.example.com\n        client_id: telescope\n        client_secret: s\n        required_claims:\n          groups: [a, b]\n        groups_claim: groups\n        group_mapping:\n          idp-admins: admins\n",
		"oidc entry without a slug": schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      - issuer_url: https://idp.example.com\n        client_id: telescope\n        client_secret: s\n",
		"oidc unknown key":          schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      - slug: kc\n        issuer_url: https://idp.example.com\n        client_id: telescope\n        client_secret: s\n        tenant: t\n",
		"oidc empty entry":          schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      -\n",
		"map with a wrong value":    schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      - slug: kc\n        issuer_url: https://idp.example.com\n        client_id: telescope\n        client_secret: s\n        group_mapping:\n          idp-admins: [admins]\n",
		"map of lists, wrong item":  schemaMinimalConfig + "auth:\n  providers:\n    oidc:\n      - slug: kc\n        issuer_url: https://idp.example.com\n        client_id: telescope\n        client_secret: s\n        required_claims:\n          groups: a\n",
	}
	valid := 0
	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			ours := validateAgainstSchema([]byte(document))
			var value any
			require.NoError(t, yaml.Unmarshal([]byte(document), &value))
			value = dropNulls(value)
			if value == nil {
				value = map[string]any{}
			}
			theirs := reference.Validate(value)
			assert.Equal(t, theirs == nil, ours == nil, "the reference validator said %v, the server said %v", theirs, ours)
			if ours == nil {
				valid++
			}
		})
	}
	assert.Greater(t, valid, 5, "the documents the two agree on must not all be invalid")
}

func TestSchema_AProblemNamesItsKey(t *testing.T) {
	for document, want := range map[string]string{
		"http:\n  adress: ':1'\n":                         "http.adress: unknown key",
		"http:\n  add: ':1'\n":                            "http.add: unknown key; did you mean http.addr?",
		"metrics: {}\n":                                   "metrics: unknown key",
		"database:\n  port: '5432'\n":                     `database.port: must be a whole number, got the string "5432"`,
		"database:\n  port: 70000\n":                      "database.port: must be between 1 and 65535, got 70000",
		"database:\n  host: ''\n":                         "database.host: must not be empty",
		"database: {}\n":                                  "database.sslmode: is required",
		"log:\n  level: verbose\n":                        `log.level: must be one of debug, info, warn, error, got "verbose"`,
		"http:\n  shutdown_delay: 10\n":                   "http.shutdown_delay: must be a string, got 10",
		"http:\n  shutdown_delay: '10'\n":                 `http.shutdown_delay: must be a duration like 30s, 5m or 1h, got "10"`,
		"http:\n  trusted_proxies: 10.0.0.0/8\n":          `http.trusted_proxies: must be a list, got the string "10.0.0.0/8"`,
		"http:\n  trusted_proxies: [a, 5]\n":              "http.trusted_proxies[1]: must be a string, got 5",
		"mcp:\n  enabled: 'no'\n":                         `mcp.enabled: must be true or false, got the string "no"`,
		"mcp:\n  logs: 5\n":                               "mcp.logs: must be a set of keys, got 5",
		"audit:\n  deleted_retention_days: -1\n":          "audit.deleted_retention_days: must be 0 or more, got -1",
		"auth:\n  providers:\n    oidc:\n      - {}\n":    "auth.providers.oidc[0].slug: is required",
		"auth:\n  providers:\n    oidc:\n      - name:\n": "auth.providers.oidc[0].client_id: is required",
	} {
		err := validateAgainstSchema([]byte(document))
		require.Error(t, err, document)
		assert.Contains(t, err.Error(), want, document)
	}
}

func TestSchema_AllProblemsComeAtOnce(t *testing.T) {
	_, err := Load(writeRawYAML(t, "http:\n  adress: ':1'\ndatabase:\n  port: five\nlogs:\n  level: info\n"))
	require.Error(t, err)
	for _, want := range []string{
		"http.adress: unknown key",
		"http.addr: is required",
		"database.port: must be a whole number",
		"logs: unknown key; did you mean log?",
		"encryption: is required",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestLoad_TheHintOfTheServerComesBeforeTheSchema(t *testing.T) {
	_, err := Load(writeRawYAML(t, strings.Replace(schemaMinimalConfig, "encryption:\n  provider: local\n  local:\n    key: "+testEncryptionKey+"\n", "", 1)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "telescope secrets generate-key", "a missing encryption section keeps its hint")
}

func TestLoad_RefusesWhatOnlyTheSchemaRefuses(t *testing.T) {
	_, err := Load(writeRawYAML(t, schemaMinimalConfig+"log:\n  level: INFO\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `log.level: must be one of debug, info, warn, error, got "INFO"`)

	_, err = Load(writeRawYAML(t, strings.Replace(schemaMinimalConfig, "port: 5432", "port: 70000", 1)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database.port: must be between 1 and 65535, got 70000")
}

func TestSchema_RefusesAKeywordTheServerDoesNotCheck(t *testing.T) {
	for _, schema := range []string{
		`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","maxLength":3}}}`,
		`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"number"}}}`,
		`{"type":"object","additionalProperties":true,"properties":{"a":{"type":"string"}}}`,
		`{"type":"object","properties":{"a":{"type":"string"}}}`,
		`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"array"}}}`,
		`{"type":"object","additionalProperties":false,"required":["b"],"properties":{"a":{"type":"string"}}}`,
		`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","format":"uri"}}}`,
		`{"type":"object","additionalProperties":false,"properties":{"a":{"oneOf":[{"type":"string"}]}}}`,
	} {
		_, err := parseSchema([]byte(schema))
		assert.Error(t, err, schema)
	}
}

func TestDocs_TheExampleConfigLoads(t *testing.T) {
	const page = "../../../docs/src/content/docs/setup/config.mdx"
	data, err := os.ReadFile(page)
	if err != nil {
		t.Skipf("no docs/ directory in this tree: %v", err)
	}
	_, after, found := strings.Cut(string(data), "## Example configuration")
	require.True(t, found, "the page has no Example configuration section")
	block := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindStringSubmatch(after)
	require.NotNil(t, block, "the Example configuration section has no yaml block")

	t.Setenv("TELESCOPE_ENCRYPTION_KEY", testEncryptionKey)
	_, err = Load(writeRawYAML(t, block[1]))
	require.NoError(t, err, "the example in setup/config.mdx must be a config the server starts with")
}

func schemaLeaves(t *testing.T) []string {
	t.Helper()
	kinds := schemaKinds(t)
	var leaves []string
	for path, kind := range kinds {
		switch {
		case kind == "object", strings.Contains(path, ".*"), strings.HasSuffix(path, "[]"):
		case kind == "array" && kinds[path+"[]"] == "object":
		default:
			leaves = append(leaves, path)
		}
	}
	sort.Strings(leaves)
	return leaves
}
