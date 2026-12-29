package cmd

import (
	"slices"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/output"
)

var (
	dbKinds  = []string{"clickhouse", "starrocks"}
	k8sKind  = []string{"kubernetes"}
	allKinds = []string{"clickhouse", "starrocks", "docker", "kubernetes"}
	sqlKinds = []string{"clickhouse", "starrocks"}
)

func connectionSettings(p string) []field {
	k := p + ".{kind}."
	return []field{
		{Flag: "name", Path: p + ".name", Usage: "Name for people", Required: true},
		{Flag: "description", Path: p + ".description", Usage: "Free-form description"},
		{Flag: "host", Path: k + "host", Kinds: dbKinds, Usage: "Host name or address"},
		{Flag: "port", Path: k + "port", Kinds: dbKinds, Usage: "Port"},
		{Flag: "user", Path: k + "user", Kinds: dbKinds, Usage: "User name"},
		{Flag: "ssl", Path: k + "ssl", Kinds: dbKinds, Usage: "Connect over TLS"},
		{Flag: "verify", Path: k + "verify", Kinds: dbKinds, Usage: "Verify the server certificate"},
		{Flag: "ca-cert", Path: k + "ca_cert", Kinds: dbKinds, Usage: "CA certificate (PEM)"},
		{Flag: "client-cert", Path: k + "client_cert", Kinds: dbKinds, Usage: "Client certificate (PEM)"},
		{Flag: "server-host-name", Path: k + "server_host_name", Kinds: dbKinds, Usage: "Server name to verify the certificate against"},
		{Flag: "password", Path: k + "password", Kinds: dbKinds, Usage: "the password"},
		{Flag: "client-cert-key", Path: k + "client_cert_key", Kinds: dbKinds, Usage: "the private key of the client certificate"},
		{Flag: "address", Path: k + "address", Kinds: []string{"docker"}, Usage: "Docker daemon address, such as unix:///var/run/docker.sock"},
		{Flag: "max-concurrent-requests", Path: k + "max_concurrent_requests", Kinds: k8sKind, Usage: "Parallel log fetches per context"},
		{Flag: "auth", Path: k + "auth", Select: true, Kinds: k8sKind, Usage: "How Telescope reaches the cluster"},
		{Flag: "api-server", Path: k + "credentials.server", Kinds: k8sKind, Usage: "Address of the API server (https://host[:port])"},
		{Flag: "ca-data", Path: k + "credentials.ca_data", Kinds: k8sKind, Usage: "CA certificate of the API server (PEM)"},
		{Flag: "tls-server-name", Path: k + "credentials.tls_server_name", Kinds: k8sKind, Usage: "Server name to verify the API server certificate against"},
		{Flag: "client-cert-data", Path: k + "credentials.client_cert_data", Kinds: k8sKind, Usage: "Client certificate (PEM)"},
		{Flag: "token", Path: k + "credentials.token", Kinds: k8sKind, Usage: "the bearer token"},
		{Flag: "client-key-data", Path: k + "credentials.client_key_data", Kinds: k8sKind, Usage: "the private key of the client certificate"},
		{Flag: "kubeconfig-path", Path: k + "kubeconfig.path", Kinds: k8sKind, Usage: "Path of a kubeconfig on the Telescope server"},
		{Flag: "context-filter", Path: k + "kubeconfig.context_filter", Kinds: k8sKind, Usage: "FlyQL expression that selects kubeconfig contexts"},
		{Flag: "kubeconfig", Path: k + "kubeconfig.content", Kinds: k8sKind, Usage: "the kubeconfig"},
	}
}

var connectionView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Kind", Path: "kind", Enum: "CONNECTION_KIND_"},
		{Header: "Description", Path: "description", Wide: true},
		{Header: "Updated", Path: "update_time", Wide: true},
	},
	Name: "slug",
}

func withoutRequired(fields []field) []field {
	out := slices.Clone(fields)
	for i := range out {
		out[i].Required = false
	}
	return out
}

func newConnection(s *State) *cobra.Command {
	c := NewResource("connection", "Connections to data sources: ClickHouse, StarRocks, Docker, Kubernetes")
	slug := field{Flag: "slug", Path: "connection.slug", Arg: true}
	optionalSlug := slug
	optionalSlug.Optional = true
	create := append([]field{optionalSlug, {Flag: "kind", Path: "connection.config", Select: true, Usage: "The kind of data source", Required: true}}, connectionSettings("connection")...)
	update := append([]field{slug}, withoutRequired(connectionSettings("connection"))...)
	test := append([]field{{Flag: "slug", Path: "slug", Arg: true, Optional: true}, {Flag: "kind", Path: "connection.config", Select: true, Usage: "The kind of a draft connection"}}, withoutRequired(connectionSettings("connection"))...)
	c.AddCommand(
		s.command(op{Use: "list", Short: "List connections", Method: "ConnectionService/ListConnections", List: true, View: connectionView}),
		s.command(op{Use: "get <slug>", Short: "Show a connection; -o yaml gives a manifest", Method: "ConnectionService/GetConnection",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Kind: "Connection", Meta: []string{"slug"}, View: connectionView}),
		s.command(op{Use: "create [slug]", Short: "Create a connection", Method: "ConnectionService/CreateConnection",
			Long:   "Create a connection from flags, from a manifest (-f), or both. Secrets are read only from stdin or a file: --password-stdin, --password-file PATH.",
			Fields: create, Object: "connection", Kind: "Connection", Oneof: "connection.config", View: connectionView}),
		s.command(op{Use: "update <slug>", Short: "Change the fields of a connection named by flags or by a manifest", Method: "ConnectionService/UpdateConnection",
			Long:   "Only the fields given by flags, or present in the manifest (-f), change. A new host or port needs the stored secret again unless you hold the retarget permission.",
			Fields: update, Object: "connection", Kind: "Connection", Update: true, Oneof: "connection.config",
			Lookup: lookupKind("ConnectionService/GetConnection", "connection.slug", "config"), View: connectionView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a connection", Method: "ConnectionService/DeleteConnection",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("connection", "slug")}),
		s.unmanage("connection", "connection", op{Use: "unmanage <slug>", Method: "ConnectionService/UpdateConnection", View: connectionView,
			Fields: []field{{Flag: "slug", Path: "connection.slug", Arg: true}}}, "connection.slug"),
		s.command(op{Use: "test [slug]", Short: "Test a saved connection, a saved one with changes, or a draft",
			Long:   "With a slug: test the saved connection; flags or -f change its settings for the test only (its stored secrets are used). Without a slug: test a draft given by --kind and flags, or by -f.",
			Method: "ConnectionService/TestConnection", Fields: test, Object: "connection", Kind: "Connection", Oneof: "connection.config",
			Lookup: lookupKind("ConnectionService/GetConnection", "slug", "config"),
			View:   &output.View{Columns: []output.Column{{Header: "Contexts", Path: "matched_contexts"}, {Header: "Of", Path: "total_contexts"}}}}),
		s.command(op{Use: "databases <connection>", Short: "List the databases a connection sees", Method: "ConnectionService/ListConnectionDatabases", List: true,
			Fields: []field{{Flag: "connection", Path: "connection", Arg: true}, {Flag: "catalog", Path: "catalog", Usage: "StarRocks catalog"}},
			View:   &output.View{Columns: []output.Column{{Header: "Name", Path: "name"}}, Name: "name"}}),
		s.command(op{Use: "tables <connection>", Short: "List the tables of a database", Method: "ConnectionService/ListConnectionTables", List: true,
			Fields: []field{{Flag: "connection", Path: "connection", Arg: true}, {Flag: "database", Path: "database", Usage: "Database", Required: true}, {Flag: "catalog", Path: "catalog", Usage: "StarRocks catalog"}},
			View:   &output.View{Columns: []output.Column{{Header: "Name", Path: "name"}}, Name: "name"}}),
		s.command(op{Use: "table <connection> <database> <table>", Short: "Show the columns of a table", Method: "ConnectionService/GetConnectionTable",
			Fields: []field{{Flag: "connection", Path: "connection", Arg: true}, {Flag: "database", Path: "database", Arg: true}, {Flag: "table", Path: "table", Arg: true}, {Flag: "catalog", Path: "catalog", Usage: "StarRocks catalog"}}}),
		s.command(op{Use: "status <slug>", Short: "Show the pool, the running queries and the data source's own status", Method: "ConnectionService/GetConnectionStatus",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}}),
	)
	return c
}

func sourceSettings(p string) []field {
	k := p + ".{kind}."
	return []field{
		{Flag: "name", Path: p + ".name", Usage: "Name for people", Required: true},
		{Flag: "description", Path: p + ".description", Usage: "Free-form description"},
		{Flag: "execute-query-on-open", Path: p + ".execute_query_on_open", Usage: "Run the query when the source is opened"},
		{Flag: "catalog", Path: k + "catalog", Kinds: []string{"starrocks"}, Usage: "StarRocks catalog"},
		{Flag: "database", Path: k + "database", Kinds: sqlKinds, Usage: "Database"},
		{Flag: "table", Path: k + "table", Kinds: sqlKinds, Usage: "Table"},
		{Flag: "settings", Path: k + "settings", Kinds: sqlKinds, Usage: "Query settings"},
		{Flag: "time-column", Path: k + "time_column", Kinds: sqlKinds, Usage: "Time column"},
		{Flag: "date-column", Path: k + "date_column", Kinds: sqlKinds, Usage: "Date column"},
		{Flag: "severity-column", Path: k + "severity_column", Kinds: sqlKinds, Usage: "Severity column"},
		{Flag: "default-columns", Path: k + "default_chosen_columns", Kinds: allKinds, Usage: "Columns shown by default"},
		{Flag: "graph-window", Path: k + "graph_window", Kinds: sqlKinds, Usage: "Window of one graph query"},
		{Flag: "graph-parallel-queries", Path: k + "graph_parallel_queries", Kinds: sqlKinds, Usage: "Graph queries run at once"},
		{Flag: "sort", Path: k + "order_by", Kinds: sqlKinds, Usage: "ORDER BY of the log query"},
		{Flag: "row-filter", Path: k + "row_filter", Kinds: allKinds, Usage: "Condition that every row must match: SQL for ClickHouse and StarRocks, FlyQL for Docker and Kubernetes"},
		{Flag: "namespace", Path: k + "namespace", Kinds: k8sKind, Usage: "Namespace"},
		{Flag: "namespace-label-selector", Path: k + "namespace_label_selector", Kinds: k8sKind, Usage: "Namespace label selector"},
		{Flag: "namespace-field-selector", Path: k + "namespace_field_selector", Kinds: k8sKind, Usage: "Namespace field selector"},
		{Flag: "pod-label-selector", Path: k + "pod_label_selector", Kinds: k8sKind, Usage: "Pod label selector"},
		{Flag: "pod-field-selector", Path: k + "pod_field_selector", Kinds: k8sKind, Usage: "Pod field selector"},
		{Flag: "max-streams", Path: k + "max_streams", Kinds: k8sKind, Usage: "Containers read at once"},
	}
}

var sourceView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Kind", Path: "kind", Enum: "CONNECTION_KIND_"},
		{Header: "Connection", Path: "connection"},
		{Header: "Type", Path: "type", Enum: "SOURCE_TYPE_"},
		{Header: "Description", Path: "description", Wide: true},
		{Header: "Updated", Path: "update_time", Wide: true},
	},
	Name: "slug",
}

func newSource(s *State) *cobra.Command {
	c := NewResource("source", "Sources: the logs of a table, a set of containers or pods")
	slug := field{Flag: "slug", Path: "source.slug", Arg: true}
	optionalSlug := slug
	optionalSlug.Optional = true
	create := append([]field{optionalSlug,
		{Flag: "kind", Path: "source.config", Select: true, Usage: "The kind of the connection", Required: true},
		{Flag: "connection", Path: "source.connection", Usage: "Slug of the connection", Required: true},
		{Flag: "type", Path: "source.type", Usage: "What the source holds"},
	}, sourceSettings("source")...)
	update := append([]field{slug}, withoutRequired(sourceSettings("source"))...)
	c.AddCommand(
		s.command(op{Use: "list", Short: "List sources", Method: "SourceService/ListSources", List: true, View: sourceView,
			Fields: []field{{Flag: "access", Path: "access", Usage: "Only sources with this access"}}}),
		s.command(op{Use: "get <slug>", Short: "Show a source; -o yaml gives a manifest", Method: "SourceService/GetSource",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Kind: "Source", Meta: []string{"slug"}, View: sourceView}),
		s.command(op{Use: "create [slug]", Short: "Create a source", Method: "SourceService/CreateSource",
			Long:   "Simple fields come from flags; columns, scope and severity rules only from a manifest (-f).",
			Fields: create, Object: "source", Kind: "Source", Oneof: "source.config", View: sourceView}),
		s.command(op{Use: "update <slug>", Short: "Change the fields of a source named by flags or by a manifest", Method: "SourceService/UpdateSource",
			Fields: update, Object: "source", Kind: "Source", Update: true, Oneof: "source.config",
			Lookup: lookupKind("SourceService/GetSource", "source.slug", "config"), View: sourceView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a source", Method: "SourceService/DeleteSource",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}, Confirm: confirmDelete("source", "slug")}),
		s.unmanage("source", "source", op{Use: "unmanage <slug>", Method: "SourceService/UpdateSource", View: sourceView,
			Fields: []field{{Flag: "slug", Path: "source.slug", Arg: true}}}, "source.slug"),
		s.command(op{Use: "status <slug>", Short: "Show the status of a source and its connection", Method: "SourceService/GetSourceStatus",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}}),
		s.command(op{Use: "kubernetes-status <slug>", Short: "Show the Kubernetes metadata collector of a source", Method: "SourceService/GetKubernetesMetadataStatus",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}}}),
	)
	return c
}

func viewSettings(p string) []field {
	return []field{
		{Flag: "name", Path: p + ".name", Usage: "Name for people", Required: true},
		{Flag: "description", Path: p + ".description", Usage: "Free-form description"},
		{Flag: "scope", Path: p + ".scope", Usage: "Who sees the view", Required: true},
		{Flag: "shared", Path: p + ".shared", Usage: "Share a personal view"},
		{Flag: "columns", Path: p + ".columns", Usage: "Columns, separated by commas"},
		{Flag: "query", Path: p + ".query", Usage: "FlyQL query"},
		{Flag: "raw-query", Path: p + ".raw_query", Usage: "Raw SQL condition"},
		{Flag: "start", Path: p + ".start", Usage: "Start of the window, such as now-1h"},
		{Flag: "end", Path: p + ".end", Usage: "End of the window, such as now"},
		{Flag: "time-zone", Path: p + ".time_zone", Usage: "Time zone, such as Europe/Berlin"},
		{Flag: "limit", Path: p + ".limit", Usage: "Rows to show"},
		{Flag: "graph-group-column", Path: p + ".graph_group_column", Usage: "Column the graph is grouped by"},
		{Flag: "show-graph", Path: p + ".show_graph", Usage: "Show the graph"},
	}
}

var savedViewView = &output.View{
	Columns: []output.Column{
		{Header: "Slug", Path: "slug"},
		{Header: "Name", Path: "name"},
		{Header: "Scope", Path: "scope", Enum: "SAVED_VIEW_SCOPE_"},
		{Header: "Shared", Path: "shared"},
		{Header: "Owner", Path: "owner"},
		{Header: "Query", Path: "query", Wide: true},
	},
	Name: "slug",
}

func newView(s *State) *cobra.Command {
	c := NewResource("view", "Saved views: a stored query of a source")
	source := field{Flag: "source", Path: "source", Usage: "Slug of the source", Required: true}
	slug := field{Flag: "slug", Path: "saved_view.slug", Arg: true}
	optionalSlug := slug
	optionalSlug.Optional = true
	c.AddCommand(
		s.command(op{Use: "list", Short: "List the saved views of a source", Method: "SavedViewService/ListSavedViews", List: true, View: savedViewView,
			Fields: []field{source}}),
		s.command(op{Use: "get <slug>", Short: "Show a saved view; -o yaml gives a manifest", Method: "SavedViewService/GetSavedView",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}, source}, Kind: "SavedView", Meta: []string{"source", "slug"}, View: savedViewView}),
		s.command(op{Use: "create [slug]", Short: "Save a view of a source", Method: "SavedViewService/CreateSavedView",
			Fields: append([]field{optionalSlug, source}, viewSettings("saved_view")...), Object: "saved_view", Kind: "SavedView", View: savedViewView}),
		s.command(op{Use: "update <slug>", Short: "Change the fields of a saved view", Method: "SavedViewService/UpdateSavedView",
			Fields: append([]field{slug, source}, withoutRequired(viewSettings("saved_view"))...), Object: "saved_view", Kind: "SavedView", Update: true, View: savedViewView}),
		s.command(op{Use: "delete <slug>", Short: "Delete a saved view", Method: "SavedViewService/DeleteSavedView",
			Fields: []field{{Flag: "slug", Path: "slug", Arg: true}, source}, Confirm: confirmDelete("saved view", "source", "slug")}),
		s.unmanage("saved view", "saved_view", op{Use: "unmanage <slug>", Method: "SavedViewService/UpdateSavedView", View: savedViewView,
			Fields: []field{slug, source}}, "source", "saved_view.slug"),
	)
	return c
}
