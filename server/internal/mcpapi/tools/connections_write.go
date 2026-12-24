package tools

import (
	"context"
	"slices"
	"sort"
	"strings"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

const (
	secretsStayOut = "A secret does not go through MCP. A person must do this in the Telescope web interface."
	kindsText      = "clickhouse, starrocks, docker or kubernetes"
)

var connectionWriteErrors = append([]mcpapi.ErrorRule{
	{Match: mcpapi.Is(connsdomain.ErrInUse), Message: "Sources use this connection. Delete those sources or move them to another connection first."},
	{Match: mcpapi.Is(connsdomain.ErrUnsupportedKind), Message: "The kind must be " + kindsText + "."},
	{Match: mcpapi.Is(connsdomain.ErrSecretsUnavailable), Message: "The server cannot read the stored secrets of this connection. A person must look at it."},
	{Match: mcpapi.Is(servicesdomain.ErrConnectionNotFound), Message: "There is no connection with this slug, or this connection to Telescope may not see it. Use list_connections to see the ones in reach."},
	{Match: mcpapi.Is(servicesdomain.ErrInsufficientPermissions), Message: "There is no permission to do that on this connection. Use get_connection to see the permissions on it."},
	{Match: mcpapi.Is(servicesdomain.ErrUnsupportedKind), Message: "The kind must be " + kindsText + "."},
	{Match: mcpapi.As[*servicesdomain.DataSourceError](), ErrText: true},
}, connectionErrors...)

type connectionConfigIn struct {
	Host                  *string `json:"host,omitempty" jsonschema:"clickhouse and starrocks: the host of the server"`
	Port                  *int    `json:"port,omitempty" jsonschema:"clickhouse and starrocks: the port of the server"`
	User                  *string `json:"user,omitempty" jsonschema:"clickhouse and starrocks: the user name"`
	SSL                   *bool   `json:"ssl,omitempty" jsonschema:"clickhouse and starrocks: use TLS"`
	Verify                *bool   `json:"verify,omitempty" jsonschema:"clickhouse and starrocks: check the certificate of the server"`
	CACert                *string `json:"ca_cert,omitempty" jsonschema:"clickhouse and starrocks: a CA certificate in PEM"`
	ClientCert            *string `json:"client_cert,omitempty" jsonschema:"clickhouse and starrocks: a client certificate in PEM, without its key"`
	ServerHostName        *string `json:"server_host_name,omitempty" jsonschema:"clickhouse and starrocks: the name to expect in the certificate of the server"`
	Address               *string `json:"address,omitempty" jsonschema:"docker: the address of the daemon, for example unix:///var/run/docker.sock"`
	ContextFilter         *string `json:"context_filter,omitempty" jsonschema:"kubernetes with a kubeconfig: a FlyQL filter over the contexts"`
	MaxConcurrentRequests *int    `json:"max_concurrent_requests,omitempty" jsonschema:"kubernetes: how many requests may run at once"`
}

var configFieldsByKind = map[string][]string{
	"clickhouse": {"host", "port", "user", "ssl", "verify", "ca_cert", "client_cert", "server_host_name"},
	"starrocks":  {"host", "port", "user", "ssl", "verify", "ca_cert", "client_cert", "server_host_name"},
	"docker":     {"address"},
	"kubernetes": {"context_filter", "max_concurrent_requests"},
}

func (c connectionConfigIn) given() []string {
	set := map[string]bool{
		"host": c.Host != nil, "port": c.Port != nil, "user": c.User != nil, "ssl": c.SSL != nil, "verify": c.Verify != nil,
		"ca_cert": c.CACert != nil, "client_cert": c.ClientCert != nil, "server_host_name": c.ServerHostName != nil,
		"address": c.Address != nil, "context_filter": c.ContextFilter != nil,
		"max_concurrent_requests": c.MaxConcurrentRequests != nil,
	}
	var out []string
	for name, on := range set {
		if on {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (c connectionConfigIn) data(kind string) (connsdomain.Data, []string, error) {
	allowed, ok := configFieldsByKind[kind]
	if !ok {
		return nil, nil, mcpapi.Refuse("The kind must be %s.", kindsText)
	}
	given := c.given()
	for _, name := range given {
		if !slices.Contains(allowed, name) {
			return nil, nil, mcpapi.Refuse("The setting %s is not for a %s connection. Its settings are: %s.", name, kind, strings.Join(allowed, ", "))
		}
	}
	text := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	switch kind {
	case "clickhouse", "starrocks":
		server := connsdomain.ClickhouseData{
			Host: text(c.Host), User: text(c.User), SSL: c.SSL, Verify: c.Verify,
			CACert: c.CACert, ClientCert: c.ClientCert, ServerHostName: c.ServerHostName,
		}
		if c.Port != nil {
			server.Port = *c.Port
		}
		if kind == "starrocks" {
			out := connsdomain.StarrocksData(server)
			return &out, given, nil
		}
		return &server, given, nil
	case "docker":
		return &connsdomain.DockerData{Address: text(c.Address)}, given, nil
	}
	return &connsdomain.KubernetesData{
		AuthMode: connsdomain.KubernetesAuthInCluster, ContextFilter: c.ContextFilter, MaxConcurrentRequests: c.MaxConcurrentRequests,
	}, given, nil
}

func connectionFieldErrors(kind string, errs map[string]string) error {
	secrets, _ := connsdomain.SecretKeys(kind)
	for name := range errs {
		if slices.Contains(secrets, name) {
			return mcpapi.Refuse("%s: %s. %s", name, errs[name], secretsStayOut)
		}
	}
	return refuseFields(errs, map[string]string{"data": "config"})
}

type createConnectionIn struct {
	Kind        string             `json:"kind" jsonschema:"clickhouse, starrocks, docker or kubernetes"`
	Name        string             `json:"name" jsonschema:"the name people see"`
	Slug        string             `json:"slug,omitempty" jsonschema:"the identifier; made from the name when it is not given"`
	Description string             `json:"description,omitempty"`
	Config      connectionConfigIn `json:"config" jsonschema:"the settings of the kind"`
	managerIn
}

type updateConnectionIn struct {
	Slug        string              `json:"slug" jsonschema:"the slug of the connection to change"`
	Name        *string             `json:"name,omitempty" jsonschema:"a new name"`
	Description *string             `json:"description,omitempty" jsonschema:"a new description"`
	Config      *connectionConfigIn `json:"config,omitempty" jsonschema:"only the settings to change; the others stay"`
	managerChangeIn
}

type connectionSlugIn struct {
	Slug string `json:"slug" jsonschema:"the slug of the connection"`
}

type testConnectionOut struct {
	OK              bool   `json:"ok"`
	Error           string `json:"error,omitempty"`
	MatchedContexts any    `json:"matched_contexts,omitempty"`
	TotalContexts   int    `json:"total_contexts,omitempty"`
}

func (d Deps) connectionWriteTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "create_connection",
			Title: "Create a connection",
			Description: "Creates a connection without secrets: a Docker daemon, a Kubernetes connection that uses the " +
				"cluster Telescope runs in, or a ClickHouse or StarRocks server that needs no password. No tool takes a " +
				"password, a key, a token or a kubeconfig: a person makes a connection that needs one in the web interface.",
			Needs:   needs(rbac.RoleKindGlobal, rbac.PermGlobalCreateConnection),
			Visible: holds(rbac.RoleKindGlobal, rbac.PermGlobalCreateConnection),
			Errors:  connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in createConnectionIn) (string, error) {
			data, _, err := in.Config.data(in.Kind)
			if err != nil {
				return "", err
			}
			c, fieldErrs, err := d.Connections.Create(ctx, caller, connsdomain.Input{
				Kind: in.Kind, Slug: in.Slug, Name: in.Name, Description: in.Description, Data: data, ManagedBy: in.Manager,
			})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", connectionFieldErrors(in.Kind, fieldErrs)
			}
			return asJSON(connectionDetail(c))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "update_connection",
			Title: "Change a connection",
			Description: "Changes the name, the description or some settings of a connection; what is not given stays. " +
				"The kind cannot change. A change of where the connection goes (host, port, TLS, CA certificate) is refused " +
				"when the connection has stored secrets: they would go to the new place, and a secret does not go through MCP.",
			Idempotent: true,
			Needs:      needs(rbac.RoleKindConnection, rbac.PermConnectionEdit),
			Visible:    holds(rbac.RoleKindConnection, rbac.PermConnectionEdit),
			Errors:     connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in updateConnectionIn) (string, error) {
			current, err := d.Connections.Get(ctx, caller, in.Slug)
			if err != nil {
				return "", err
			}
			change := connsdomain.Input{ManagedBy: in.Manager}
			var paths []string
			if in.Name != nil {
				change.Name = *in.Name
				paths = append(paths, "name")
			}
			if in.Description != nil {
				change.Description = *in.Description
				paths = append(paths, "description")
			}
			if in.Config != nil {
				data, given, err := in.Config.data(current.Kind)
				if err != nil {
					return "", err
				}
				if len(given) > 0 {
					change.Data = data
				}
				for _, name := range given {
					paths = append(paths, "data."+name)
				}
			}
			if len(paths) == 0 && in.Manager == nil {
				return "", mcpapi.Refuse(nothingToChange)
			}
			c, fieldErrs, err := d.Connections.Update(ctx, caller, in.Slug, change, patch.Of(paths...), connsdomain.RetargetNever)
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", connectionFieldErrors(current.Kind, fieldErrs)
			}
			return asJSON(connectionDetail(c))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "delete_connection",
			Title:       "Delete a connection",
			Description: "Deletes a connection with its stored secrets. It cannot be undone. A connection that sources use is not deleted.",
			Destructive: true,
			Needs:       needs(rbac.RoleKindConnection, rbac.PermConnectionDelete),
			Visible:     holds(rbac.RoleKindConnection, rbac.PermConnectionDelete),
			Errors:      connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in managedConnectionSlugIn) (string, error) {
			if _, err := d.Connections.Delete(ctx, caller, in.Slug, ""); err != nil {
				return "", err
			}
			return asJSON(deletedOut{Deleted: in.Slug})
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "test_connection",
			Title: "Test a connection",
			Description: "Asks Telescope to reach the target of a stored connection with its stored settings and secrets, " +
				"and says if it worked. It changes nothing.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindConnection, rbac.PermConnectionEdit),
			Visible:  holds(rbac.RoleKindConnection, rbac.PermConnectionEdit),
			Errors:   connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in connectionSlugIn) (string, error) {
			res, fieldErrs, err := d.Services.TestExistingConnection(ctx, caller, in.Slug, servicesdomain.ConnectionOverrides{}, connsdomain.RetargetNever)
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, nil)
			}
			return asJSON(testConnectionOut{OK: res.Result, Error: res.Error, MatchedContexts: res.MatchedContexts, TotalContexts: res.TotalContexts})
		}),
	}
}

type browseIn struct {
	Connection string `json:"connection" jsonschema:"the slug of a clickhouse or starrocks connection"`
	Catalog    string `json:"catalog,omitempty" jsonschema:"starrocks only: the catalog"`
}

type browseTablesIn struct {
	Connection string `json:"connection" jsonschema:"the slug of a clickhouse or starrocks connection"`
	Catalog    string `json:"catalog,omitempty" jsonschema:"starrocks only: the catalog"`
	Database   string `json:"database" jsonschema:"the database, as list_connection_databases returns it"`
}

type browseTableIn struct {
	Connection string `json:"connection" jsonschema:"the slug of a clickhouse or starrocks connection"`
	Catalog    string `json:"catalog,omitempty" jsonschema:"starrocks only: the catalog"`
	Database   string `json:"database" jsonschema:"the database"`
	Table      string `json:"table" jsonschema:"the table, as list_connection_tables returns it"`
}

type namesOut struct {
	Items []string `json:"items"`
}

type tableOut struct {
	Columns []columnOut `json:"columns"`
}

func namesOf(names []string, fieldErrs datasources.FieldErrors, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if len(fieldErrs) > 0 {
		return "", refuseFields(fieldErrs, nil)
	}
	if names == nil {
		names = []string{}
	}
	return asJSON(namesOut{Items: names})
}

func (d Deps) connectionBrowseTools() []mcpapi.Tool {
	needed := needs(rbac.RoleKindConnection, rbac.PermConnectionUse)
	visible := holds(rbac.RoleKindConnection, rbac.PermConnectionUse)
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "list_connection_databases",
			Title:       "List the databases of a connection",
			Description: "Lists the databases a ClickHouse or StarRocks connection can see. Use it to find where a new source reads from.",
			ReadOnly:    true,
			Needs:       needed,
			Visible:     visible,
			Errors:      connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in browseIn) (string, error) {
			return namesOf(d.Services.ListDatabases(ctx, caller, servicesdomain.BrowseInput{Connection: in.Connection, Catalog: in.Catalog}))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:        "list_connection_tables",
			Title:       "List the tables of a database",
			Description: "Lists the tables of one database that a ClickHouse or StarRocks connection can see.",
			ReadOnly:    true,
			Needs:       needed,
			Visible:     visible,
			Errors:      connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in browseTablesIn) (string, error) {
			return namesOf(d.Services.ListTables(ctx, caller, servicesdomain.BrowseInput{
				Connection: in.Connection, Catalog: in.Catalog, Database: in.Database,
			}))
		}),
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "get_connection_table",
			Title: "Get the columns of a table",
			Description: "Returns the columns of one table as the database describes them: name, type and comment. " +
				"The answer has the form that create_source takes in columns.",
			ReadOnly: true,
			Needs:    needed,
			Visible:  visible,
			Errors:   connectionWriteErrors,
		}, func(ctx context.Context, caller model.Principal, in browseTableIn) (string, error) {
			cols, fieldErrs, err := d.Services.GetTable(ctx, caller, servicesdomain.BrowseInput{
				Connection: in.Connection, Catalog: in.Catalog, Database: in.Database, Table: in.Table,
			})
			if err != nil {
				return "", err
			}
			if len(fieldErrs) > 0 {
				return "", refuseFields(fieldErrs, nil)
			}
			out := tableOut{Columns: make([]columnOut, 0, len(cols))}
			for _, c := range cols {
				out.Columns = append(out.Columns, columnOut{
					Name: c.Name, DisplayName: c.DisplayName, Type: c.Type, Description: c.Description,
					JSONString: c.JSONString, GroupBy: c.GroupBy, Facet: c.Facet, Autocomplete: c.Autocomplete, Suggest: c.Suggest,
				})
			}
			return asJSON(out)
		}),
	}
}

type managedConnectionSlugIn struct {
	connectionSlugIn
	mcpapi.ManagerArg
}
