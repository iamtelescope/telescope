package tools

import (
	"context"
	"time"

	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/rbac"
)

var guardrailErrors = []mcpapi.ErrorRule{
	{Match: mcpapi.Is(guardrailsdomain.ErrNotFound), Message: "There is no such source, or it is not in reach. Use list_sources to see the ones that are."},
	{Match: mcpapi.Is(guardrailsdomain.ErrInsufficientPermissions), Message: "There is no permission to see the limits of this source."},
}

type resourceOut struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

type quotaCounterOut struct {
	Counter  string      `json:"counter"`
	On       resourceOut `json:"on"`
	Used     int         `json:"used"`
	Limit    int         `json:"limit"`
	Period   string      `json:"period,omitempty"`
	ResetsIn string      `json:"resets_in,omitempty"`
}

type quotaOut struct {
	Timeout       string            `json:"timeout"`
	MaxTimeRange  string            `json:"max_time_range,omitempty"`
	MaxRows       int               `json:"max_rows,omitempty"`
	MaxBytes      int               `json:"max_bytes,omitempty"`
	StreamBytes   int               `json:"max_stream_bytes_per_minute,omitempty"`
	StreamTargets int               `json:"max_stream_targets,omitempty"`
	Counters      []quotaCounterOut `json:"counters"`
}

func durationText(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.Round(time.Second).String()
}

type getQuotaIn struct {
	Source string `json:"source" jsonschema:"the slug of the source"`
}

func (d Deps) quotaTools() []mcpapi.Tool {
	return []mcpapi.Tool{
		mcpapi.NewTool(mcpapi.ToolSpec{
			Name:  "get_quota",
			Title: "Limits on a source",
			Description: "Returns the limits that apply to this connection when it queries one source: the query timeout, " +
				"the longest time range, the most rows and bytes one answer may hold, and the counters with what is used now.",
			ReadOnly: true,
			Needs:    needs(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse),
			Visible:  holds(rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse),
			Errors:   guardrailErrors,
		}, func(ctx context.Context, caller model.Principal, in getQuotaIn) (string, error) {
			q, err := d.Guardrails.Quota(ctx, caller, in.Source)
			if err != nil {
				return "", err
			}
			out := quotaOut{
				Timeout: durationText(q.Timeout), MaxRows: q.MCPLogs.MaxRows, MaxBytes: q.MCPLogs.MaxBytes,
				Counters: make([]quotaCounterOut, 0, len(q.Counters)),
			}
			if q.MaxTimeRange != nil {
				out.MaxTimeRange = durationText(*q.MaxTimeRange)
			}
			if q.StreamBytes != nil {
				out.StreamBytes = q.StreamBytes.Value
			}
			if q.StreamTargets != nil {
				out.StreamTargets = q.StreamTargets.Value
			}
			for _, c := range q.Counters {
				out.Counters = append(out.Counters, quotaCounterOut{
					Counter: string(c.Counter), On: resourceOut{Kind: string(c.Resource.Kind), Name: c.Resource.Name},
					Used: c.Used, Limit: c.Limit, Period: durationText(c.Period), ResetsIn: durationText(c.ResetIn),
				})
			}
			return asJSON(out)
		}),
	}
}
