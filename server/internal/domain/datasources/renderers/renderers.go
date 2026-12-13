package renderers

import (
	flyql "github.com/iamtelescope/flyql/golang/v2"
	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	flytrans "github.com/iamtelescope/flyql/golang/v2/transformers"
)

const (
	MaxPerColumn  = 1
	CodeChainLong = "RENDERER_CHAIN_NOT_ALLOWED"
)

type renderer struct {
	flycols.BaseRenderer
	name string
	args []flytrans.ArgSpec
}

func (r renderer) Name() string                  { return r.name }
func (r renderer) ArgSchema() []flytrans.ArgSpec { return r.args }
func (r renderer) Metadata() map[string]any      { return map[string]any{"output": "html"} }

func optionalString() flytrans.ArgSpec { return flytrans.ArgSpec{Type: flyqltype.String} }

func all() []renderer {
	return []renderer{
		{name: "highlight", args: []flytrans.ArgSpec{optionalString()}},
		{name: "hl", args: []flytrans.ArgSpec{optionalString()}},
		{name: "href", args: []flytrans.ArgSpec{{Type: flyqltype.String, Required: true}, optionalString()}},
	}
}

func Registry() *flycols.RendererRegistry {
	r := flycols.DefaultRendererRegistry()
	for _, rend := range all() {
		_ = r.Register(rend)
	}
	r.SetDiagnose(func(col flycols.ParsedColumn, chain []flycols.Renderer) []flyql.Diagnostic {
		if len(chain) <= MaxPerColumn {
			return nil
		}
		var rng flyql.Range
		if len(col.RendererRanges) > MaxPerColumn {
			rng = col.RendererRanges[MaxPerColumn].NameRange
		}
		return []flyql.Diagnostic{{
			Range:    rng,
			Code:     CodeChainLong,
			Severity: flyql.SeverityError,
			Message:  "at most one renderer per column",
		}}
	})
	return r
}
