package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

func guardrailSettings(p string) []field {
	return []field{
		{Flag: "max-concurrent", Path: p + ".max_concurrent", Usage: "Queries at once, for everyone"},
		{Flag: "max-concurrent-per-user", Path: p + ".max_concurrent_per_user", Usage: "Queries at once, per user"},
		{Flag: "rate", Path: p + ".rate", Usage: "Queries per period, for everyone"},
		{Flag: "rate-per-user", Path: p + ".rate_per_user", Usage: "Queries per period, per user"},
		{Flag: "timeout", Path: p + ".timeout", Usage: "Longest query"},
		{Flag: "max-time-range", Path: p + ".max_time_range", Usage: "Widest time window of a query"},
		{Flag: "mcp-logs-max-rows", Path: p + ".mcp_logs_max_rows", Usage: "Rows an MCP client gets per query"},
		{Flag: "mcp-logs-max-bytes", Path: p + ".mcp_logs_max_bytes", Usage: "Bytes an MCP client gets per query"},
		{Flag: "max-streams", Path: p + ".max_streams", Usage: "Live streams at once, for everyone"},
		{Flag: "max-streams-per-user", Path: p + ".max_streams_per_user", Usage: "Live streams at once, per user"},
		{Flag: "max-stream-bytes-per-minute", Path: p + ".max_stream_bytes_per_minute", Usage: "Bytes a stream sends per minute"},
		{Flag: "max-stream-targets", Path: p + ".max_stream_targets", Usage: "Containers or pods in one stream"},
	}
}

func overrideSettings(p string) []field {
	return []field{
		{Flag: "max-concurrent-per-user", Path: p + ".max_concurrent_per_user", Usage: "Queries at once"},
		{Flag: "rate-per-user", Path: p + ".rate_per_user", Usage: "Queries per period"},
		{Flag: "timeout", Path: p + ".timeout", Usage: "Longest query"},
		{Flag: "max-time-range", Path: p + ".max_time_range", Usage: "Widest time window of a query"},
		{Flag: "bypass-shared", Path: p + ".bypass_shared", Usage: "Do not count against the limits for everyone"},
		{Flag: "mcp-logs-max-rows", Path: p + ".mcp_logs_max_rows", Usage: "Rows an MCP client gets per query"},
		{Flag: "mcp-logs-max-bytes", Path: p + ".mcp_logs_max_bytes", Usage: "Bytes an MCP client gets per query"},
		{Flag: "max-streams-per-user", Path: p + ".max_streams_per_user", Usage: "Live streams at once"},
		{Flag: "max-stream-bytes-per-minute", Path: p + ".max_stream_bytes_per_minute", Usage: "Bytes a stream sends per minute"},
		{Flag: "max-stream-targets", Path: p + ".max_stream_targets", Usage: "Containers or pods in one stream"},
	}
}

func systemSettings(p string) []field {
	return []field{
		{Flag: "api-rate-per-user", Path: p + ".api_rate_per_user", Usage: "gRPC calls per period, per user"},
		{Flag: "mcp-rate-per-user", Path: p + ".mcp_rate_per_user", Usage: "MCP calls per period, per user"},
	}
}

var guardrailsView = &output.View{
	Columns: []output.Column{
		{Header: "Kind", Path: "resource.kind", Enum: "RESOURCE_KIND_"},
		{Header: "Name", Path: "resource.name"},
		{Header: "Concurrent", Path: "max_concurrent"},
		{Header: "Per user", Path: "max_concurrent_per_user"},
		{Header: "Rate", Path: "rate"},
		{Header: "Rate per user", Path: "rate_per_user"},
		{Header: "Timeout", Path: "timeout"},
		{Header: "Time range", Path: "max_time_range"},
		{Header: "Streams", Path: "max_streams", Wide: true},
		{Header: "Streams per user", Path: "max_streams_per_user", Wide: true},
	},
}

var overrideView = &output.View{
	Columns: []output.Column{
		{Header: "Kind", Path: "resource.kind", Enum: "RESOURCE_KIND_"},
		{Header: "Name", Path: "resource.name"},
		{Header: "Subject", Path: "subject.kind", Enum: "SUBJECT_KIND_"},
		{Header: "Who", Path: "subject.name"},
		{Header: "Concurrent", Path: "max_concurrent_per_user"},
		{Header: "Rate", Path: "rate_per_user"},
		{Header: "Bypass", Path: "bypass_shared"},
	},
}

var systemOverrideView = &output.View{
	Columns: []output.Column{
		{Header: "Subject", Path: "subject.kind", Enum: "SUBJECT_KIND_"},
		{Header: "Who", Path: "subject.name"},
		{Header: "API rate", Path: "api_rate_per_user"},
		{Header: "MCP rate", Path: "mcp_rate_per_user"},
	},
}

func newGuardrails(s *State) *cobra.Command {
	c := NewResource("guardrails", "Guardrails: query limits of connections and sources, and their overrides")
	c.Long = "Guardrails of a connection or a source are addressed as connection/SLUG or source/SLUG. Overrides change them for one user, group or service account. The system guardrails limit gRPC and MCP calls."
	resource := field{Flag: "resource", Path: "resource", Arg: true}
	subject := field{Flag: "subject", Path: "subject", Arg: true}
	override := &cobra.Command{Use: "override", Short: "Guardrails of one subject on a connection or a source"}
	override.AddCommand(
		s.command(op{Use: "list", Short: "List overrides", Method: "GuardrailService/ListGuardrailOverrides", List: true, View: overrideView,
			Fields: []field{{Flag: "resource", Path: "resource", Usage: "Only overrides on this object"}, {Flag: "subject", Path: "subject", Usage: "Only overrides of this subject"}}}),
		s.command(op{Use: "get <resource> <subject>", Short: "Show an override; -o yaml gives a manifest", Method: "GuardrailService/GetGuardrailOverride",
			Fields: []field{resource, subject}, Kind: "GuardrailOverride", Meta: []string{"resource", "subject"}, View: overrideView}),
		s.command(op{Use: "create <resource> <subject>", Short: "Create an override", Method: "GuardrailService/CreateGuardrailOverride",
			Fields: append([]field{{Flag: "resource", Path: "guardrail_override.resource", Arg: true}, {Flag: "subject", Path: "guardrail_override.subject", Arg: true}}, overrideSettings("guardrail_override")...),
			Object: "guardrail_override", Kind: "GuardrailOverride", View: overrideView}),
		s.command(op{Use: "update <resource> <subject>", Short: "Change an override", Method: "GuardrailService/UpdateGuardrailOverride",
			Fields: append([]field{{Flag: "resource", Path: "guardrail_override.resource", Arg: true}, {Flag: "subject", Path: "guardrail_override.subject", Arg: true}}, overrideSettings("guardrail_override")...),
			Object: "guardrail_override", Kind: "GuardrailOverride", Update: true, View: overrideView}),
		s.command(op{Use: "delete <resource> <subject>", Short: "Delete an override", Method: "GuardrailService/DeleteGuardrailOverride",
			Fields: []field{resource, subject}, Confirm: confirmDelete("the override of", "subject", "resource")}),
		s.unmanage("the override of", "guardrail_override", op{Use: "unmanage <resource> <subject>", Method: "GuardrailService/UpdateGuardrailOverride", View: overrideView,
			Fields: []field{{Flag: "resource", Path: "guardrail_override.resource", Arg: true}, {Flag: "subject", Path: "guardrail_override.subject", Arg: true}}},
			"guardrail_override.subject", "guardrail_override.resource"),
	)
	systemOverride := &cobra.Command{Use: "override", Short: "System guardrails of one subject"}
	systemOverride.AddCommand(
		s.command(op{Use: "list", Short: "List system overrides", Method: "GuardrailService/ListSystemGuardrailOverrides", List: true, View: systemOverrideView}),
		s.command(op{Use: "get <subject>", Short: "Show a system override; -o yaml gives a manifest", Method: "GuardrailService/GetSystemGuardrailOverride",
			Fields: []field{subject}, Kind: "SystemGuardrailOverride", Meta: []string{"subject"}, View: systemOverrideView}),
		s.command(op{Use: "create <subject>", Short: "Create a system override", Method: "GuardrailService/CreateSystemGuardrailOverride",
			Fields: append([]field{{Flag: "subject", Path: "system_guardrail_override.subject", Arg: true}}, systemSettings("system_guardrail_override")...),
			Object: "system_guardrail_override", Kind: "SystemGuardrailOverride", View: systemOverrideView}),
		s.command(op{Use: "update <subject>", Short: "Change a system override", Method: "GuardrailService/UpdateSystemGuardrailOverride",
			Fields: append([]field{{Flag: "subject", Path: "system_guardrail_override.subject", Arg: true}}, systemSettings("system_guardrail_override")...),
			Object: "system_guardrail_override", Kind: "SystemGuardrailOverride", Update: true, View: systemOverrideView}),
		s.command(op{Use: "delete <subject>", Short: "Delete a system override", Method: "GuardrailService/DeleteSystemGuardrailOverride",
			Fields: []field{subject}, Confirm: confirmDelete("the system override of", "subject")}),
		s.unmanage("the system override of", "system_guardrail_override", op{Use: "unmanage <subject>", Method: "GuardrailService/UpdateSystemGuardrailOverride", View: systemOverrideView,
			Fields: []field{{Flag: "subject", Path: "system_guardrail_override.subject", Arg: true}}}, "system_guardrail_override.subject"),
	)
	system := &cobra.Command{Use: "system", Short: "Limits of gRPC and MCP calls per user"}
	system.AddCommand(
		s.command(op{Use: "get", Short: "Show the system guardrails; -o yaml gives a manifest", Method: "GuardrailService/GetSystemGuardrails", Kind: "SystemGuardrails",
			View: &output.View{Columns: []output.Column{{Header: "API rate per user", Path: "api_rate_per_user"}, {Header: "MCP rate per user", Path: "mcp_rate_per_user"}}}}),
		s.command(op{Use: "update", Short: "Change the system guardrails", Method: "GuardrailService/UpdateSystemGuardrails",
			Fields: systemSettings("system_guardrails"), Object: "system_guardrails", Kind: "SystemGuardrails", Update: true}),
		s.unmanage("the system guardrails", "system_guardrails", op{Method: "GuardrailService/UpdateSystemGuardrails"}),
		systemOverride,
	)
	c.AddCommand(
		s.command(op{Use: "list", Short: "List the guardrails of every connection and source you may see", Method: "GuardrailService/ListGuardrails", List: true, View: guardrailsView}),
		s.command(op{Use: "get <resource>", Short: "Show the guardrails of connection/SLUG or source/SLUG; -o yaml gives a manifest", Method: "GuardrailService/GetGuardrails",
			Fields: []field{resource}, Kind: "Guardrails", Meta: []string{"resource"}, View: guardrailsView}),
		s.command(op{Use: "update <resource>", Short: "Change the guardrails of connection/SLUG or source/SLUG", Method: "GuardrailService/UpdateGuardrails",
			Fields: append([]field{{Flag: "resource", Path: "guardrails.resource", Arg: true}}, guardrailSettings("guardrails")...),
			Object: "guardrails", Kind: "Guardrails", Update: true, View: guardrailsView}),
		s.unmanage("the guardrails of", "guardrails", op{Use: "unmanage <resource>", Method: "GuardrailService/UpdateGuardrails", View: guardrailsView,
			Fields: []field{{Flag: "resource", Path: "guardrails.resource", Arg: true}}}, "guardrails.resource"),
		s.command(op{Use: "usage", Short: "Show what the guardrails count now", Method: "GuardrailService/ListGuardrailUsage", List: true,
			View: &output.View{Columns: []output.Column{
				{Header: "Kind", Path: "resource.kind", Enum: "RESOURCE_KIND_"}, {Header: "Name", Path: "resource.name"},
				{Header: "Counter", Path: "counter", Enum: "GUARDRAIL_COUNTER_"}, {Header: "Subject", Path: "subject.name"},
				{Header: "Used", Path: "used"}, {Header: "Limit", Path: "limit"}, {Header: "Resets", Path: "reset_time", Wide: true},
			}}}),
		override,
		system,
	)
	return c
}

func newSettings(s *State) *cobra.Command {
	c := NewResource("settings", "System settings of the server")
	view := &output.View{Columns: []output.Column{{Header: "MCP access", Path: "mcp_access", Enum: "MCP_ACCESS_"}, {Header: "Updated", Path: "update_time"}}}
	c.AddCommand(
		s.command(op{Use: "get", Short: "Show the system settings; -o yaml gives a manifest", Method: "SystemSettingsService/GetSystemSettings", Kind: "SystemSettings", View: view}),
		s.command(op{Use: "update", Short: "Change the system settings", Method: "SystemSettingsService/UpdateSystemSettings",
			Fields: []field{{Flag: "mcp-access", Path: "system_settings.mcp_access", Usage: "Who may use MCP"}},
			Object: "system_settings", Kind: "SystemSettings", Update: true, View: view}),
		s.unmanage("the system settings", "system_settings", op{Method: "SystemSettingsService/UpdateSystemSettings", View: view}),
	)
	return c
}

func newQuota(s *State) *cobra.Command {
	c := NewResource("quota", "Your limits and what is left of them")
	c.AddCommand(
		s.command(op{Use: "get <source>", Short: "Show your limits on a source and what is used", Method: "GuardrailService/GetQuota",
			Fields: []field{{Flag: "source", Path: "source", Arg: true}}}),
		s.command(op{Use: "system", Short: "Show your limits of gRPC and MCP calls", Method: "GuardrailService/GetSystemQuota"}),
	)
	return c
}

const auditWindow = 24 * time.Hour

func auditSince(cmd *cobra.Command, m protoreflect.Message) error {
	fields := m.Descriptor().Fields()
	startFd, endFd := fields.ByName("start_time"), fields.ByName("end_time")
	since, _ := cmd.Flags().GetDuration("since")
	if since < 0 {
		return errs.Usage(fmt.Sprintf("--since %s must be positive.", since))
	}
	if since > 0 && cmd.Flags().Changed("from") {
		return errs.Usage("Use --since or --from, not both.")
	}
	if !m.Has(endFd) {
		end := timestamppb.New(time.Now().UTC().Truncate(time.Second))
		m.Set(endFd, protoreflect.ValueOfMessage(end.ProtoReflect()))
	}
	if !m.Has(startFd) {
		if since == 0 {
			since = auditWindow
		}
		end := m.Get(endFd).Message().Interface().(*timestamppb.Timestamp).AsTime()
		start := timestamppb.New(end.Add(-since))
		m.Set(startFd, protoreflect.ValueOfMessage(start.ProtoReflect()))
	}
	return nil
}

func auditPin(m protoreflect.Message) ([]string, []string) {
	fields := m.Descriptor().Fields()
	at := func(name protoreflect.Name) string {
		return m.Get(fields.ByName(name)).Message().Interface().(*timestamppb.Timestamp).AsTime().UTC().Format(time.RFC3339)
	}
	return []string{"since", "from", "to"}, []string{"--from", at("start_time"), "--to", at("end_time")}
}

func newAudit(s *State) *cobra.Command {
	c := NewResource("audit", "The audit log")
	list := s.command(op{Use: "list", Short: "List audit events, newest first", Method: "AuditService/ListAuditEvents", List: true,
		Long: "Without --from or --since it shows the last 24 hours; without --to, up to now. --filter takes FlyQL over the fields that audit schema lists. --resource, --subject and --mine show the history of one object or person.",
		Fields: []field{
			{Flag: "from", Path: "start_time", Usage: "Events from this time"},
			{Flag: "to", Path: "end_time", Usage: "Events before this time"},
			{Flag: "resource", Path: "resource", Usage: "The history of this object"},
			{Flag: "subject", Path: "subject", Usage: "The history of this subject"},
			{Flag: "mine", Path: "mine", Usage: "Your own history"},
			{Flag: "settled", Path: "settled", Usage: "Only events older than the write delay, so that pages do not move"},
		},
		Prepare: auditSince,
		Pin:     auditPin,
		View: &output.View{Columns: []output.Column{
			{Header: "Time", Path: "create_time"}, {Header: "Action", Path: "action"}, {Header: "Outcome", Path: "outcome"},
			{Header: "Actor", Path: "actor_name"}, {Header: "Target", Path: "target_kind"}, {Header: "Name", Path: "target_slug"},
			{Header: "Via", Path: "via", Wide: true}, {Header: "IP", Path: "ip", Wide: true}, {Header: "User agent", Path: "user_agent", Wide: true},
		}, Name: "id"}})
	list.Flags().Duration("since", 0, "Events of this last period, such as 24h")
	c.AddCommand(
		list,
		s.command(op{Use: "schema", Short: "List the fields --filter of audit list can use", Method: "AuditService/GetAuditFilterSchema"}),
	)
	return c
}
