package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strconv"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/iamtelescope/telescope/internal/common"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
)

const (
	DefaultToolTimeout      = 50 * time.Second
	DefaultMaxResponseBytes = 128 << 10

	methodListTools = "tools/list"
	methodCallTool  = "tools/call"

	messageInternal = "The tool failed because of an internal error. Try again later."
)

var coverageErrors = []ErrorRule{
	{Match: As[*rbac.NotCoveredError](), ErrText: true},
	{Match: As[*rbac.BindingsNotCoveredError](), ErrText: true},
	{Match: As[*rbac.RoleChangeNotCoveredError](), ErrText: true},
}

type ManagerArg struct {
	IgnoreManager bool `json:"ignore_manager,omitempty" jsonschema:"true: change it although another tool manages it; only when the person asks"`
}

func (a ManagerArg) IgnoresManager() bool { return a.IgnoreManager }

type ignoresManager interface{ IgnoresManager() bool }

type UserError struct {
	Message string
}

func (e *UserError) Error() string { return e.Message }

func Refuse(format string, args ...any) error {
	return &UserError{Message: fmt.Sprintf(format, args...)}
}

type ErrorRule struct {
	Match   func(error) bool
	Message string
	ErrText bool
}

func As[T error]() func(error) bool {
	return func(err error) bool {
		var t T
		return errors.As(err, &t)
	}
}

func Is(target error) func(error) bool {
	return func(err error) bool { return errors.Is(err, target) }
}

type ToolSpec struct {
	Name        string
	Title       string
	Description string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	Needs       string
	Visible     func(ctx context.Context, caller model.Principal) (bool, error)
	HiddenArgs  func(ctx context.Context, caller model.Principal) ([]string, error)
	OwnBudget   bool
	Errors      []ErrorRule
}

type Tool struct {
	spec   ToolSpec
	schema *jsonschema.Schema
	add    func(*registry)
}

func (t Tool) Spec() ToolSpec { return t.spec }

func (t Tool) InputSchema() ([]byte, error) { return json.Marshal(t.schema) }

func NewTool[In any](spec ToolSpec, call func(ctx context.Context, caller model.Principal, in In) (string, error)) Tool {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("mcpapi: tool %q: %v", spec.Name, err))
	}
	return Tool{spec: spec, schema: schema, add: func(r *registry) {
		closed := false
		destructive := spec.Destructive && !spec.ReadOnly
		mcp.AddTool(r.server, &mcp.Tool{
			Name:        spec.Name,
			Title:       spec.Title,
			Description: spec.Description,
			InputSchema: schema,
			Annotations: &mcp.ToolAnnotations{
				Title:           spec.Title,
				ReadOnlyHint:    spec.ReadOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  spec.Idempotent || spec.ReadOnly,
				OpenWorldHint:   &closed,
			},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			caller, ok := callerFrom(ctx)
			if !ok {
				return nil, nil, errors.New("no caller")
			}
			if arg, ok := any(in).(ignoresManager); ok {
				ctx = managed.WithIgnore(ctx, arg.IgnoresManager())
			}
			text, err := call(ctx, caller, in)
			if err == nil && !spec.OwnBudget && len(text) > r.maxBytes {
				err = Refuse("The answer is %d bytes, and the limit is %d. Ask for less: a smaller limit, a narrower filter or fewer fields.", len(text), r.maxBytes)
			}
			if err == nil {
				return textResult(text, false), nil, nil
			}
			if errors.Is(err, context.Canceled) && ctx.Err() != nil && !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
				setOutcome(ctx, toolCanceled)
				return nil, nil, err
			}
			message, outcome := r.explain(ctx, spec, err)
			setOutcome(ctx, outcome)
			return textResult(message, true), nil, nil
		})
	}}
}

func textResult(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: isError, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func callerFrom(ctx context.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(ctx)
	if !ok || info == nil {
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

type callState struct {
	outcome string
	attrs   []slog.Attr
}

func Record(ctx context.Context, attrs ...slog.Attr) {
	if st, ok := ctx.Value(callStateKey{}).(*callState); ok {
		st.attrs = append(st.attrs, attrs...)
	}
}

func withoutArgs(t *mcp.Tool, hidden []string) *mcp.Tool {
	schema, ok := t.InputSchema.(*jsonschema.Schema)
	if !ok || len(hidden) == 0 {
		return t
	}
	narrowed := *schema
	narrowed.Properties = make(map[string]*jsonschema.Schema, len(schema.Properties))
	for name, prop := range schema.Properties {
		if !slices.Contains(hidden, name) {
			narrowed.Properties[name] = prop
		}
	}
	narrowed.Required = slices.DeleteFunc(slices.Clone(schema.Required), func(name string) bool { return slices.Contains(hidden, name) })
	narrowed.PropertyOrder = slices.DeleteFunc(slices.Clone(schema.PropertyOrder), func(name string) bool { return slices.Contains(hidden, name) })
	out := *t
	out.InputSchema = &narrowed
	return &out
}

type callStateKey struct{}

func setOutcome(ctx context.Context, outcome string) {
	if st, ok := ctx.Value(callStateKey{}).(*callState); ok {
		st.outcome = outcome
	}
}

type registry struct {
	server   *mcp.Server
	specs    map[string]ToolSpec
	timeout  time.Duration
	maxBytes int
	prepare  func(ctx context.Context, caller model.Principal) (context.Context, error)
	logger   *slog.Logger
}

func newRegistry(server *mcp.Server, o Options) *registry {
	r := &registry{
		server: server, specs: map[string]ToolSpec{}, timeout: o.ToolTimeout,
		maxBytes: o.MaxResponseBytes, prepare: o.PrepareTools, logger: o.Logger,
	}
	if r.timeout <= 0 {
		r.timeout = DefaultToolTimeout
	}
	if r.maxBytes <= 0 {
		r.maxBytes = DefaultMaxResponseBytes
	}
	for _, t := range o.Tools {
		if t.spec.Visible == nil {
			panic(fmt.Sprintf("mcpapi: tool %q has no Visible check", t.spec.Name))
		}
		if _, dup := r.specs[t.spec.Name]; dup {
			panic(fmt.Sprintf("mcpapi: tool %q is registered twice", t.spec.Name))
		}
		r.specs[t.spec.Name] = t.spec
		t.add(r)
	}
	server.AddReceivingMiddleware(r.middleware)
	return r
}

func (r *registry) explain(ctx context.Context, spec ToolSpec, err error) (string, string) {
	var refused *UserError
	if errors.As(err, &refused) {
		return refused.Message, toolRefused
	}
	var quota *guardrailsdomain.QuotaError
	if errors.As(err, &quota) {
		return quota.Error(), toolRefused
	}
	var limit *guardrailsdomain.TimeoutError
	if errors.As(err, &limit) {
		return limit.Error(), toolTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("The tool ran longer than %s and was stopped. Ask for less: a shorter time range, fewer rows or a narrower filter.", r.timeout), toolTimeout
	}
	var elsewhere *managed.ElsewhereError
	if errors.As(err, &elsewhere) {
		return fmt.Sprintf("Nothing was changed: the object is managed by %s, and its next run can undo a change made here. Tell the person; call again with ignore_manager set to true only if they ask to change it here anyway.", strconv.Quote(elsewhere.By)), toolRefused
	}
	var invalid *listing.InvalidError
	if errors.As(err, &invalid) {
		return fmt.Sprintf("The argument %s is not valid: %s.", invalid.Field, invalid.Message), toolRefused
	}
	for _, rule := range append(coverageErrors, spec.Errors...) {
		if !rule.Match(err) {
			continue
		}
		if rule.ErrText {
			return err.Error(), toolRefused
		}
		return rule.Message, toolRefused
	}
	r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool failed",
		slog.String("tool", spec.Name), slog.String("error", err.Error()))
	return messageInternal, toolFailed
}

func (r *registry) enter(ctx context.Context) (context.Context, model.Principal, error) {
	caller, ok := callerFrom(ctx)
	if !ok {
		return ctx, model.Principal{}, errors.New("no caller")
	}
	if r.prepare == nil {
		return ctx, caller, nil
	}
	prepared, err := r.prepare(ctx, caller)
	if err != nil {
		r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool preparation failed", slog.String("error", err.Error()))
		return ctx, caller, errors.New("internal error")
	}
	return prepared, caller, nil
}

func unknownTool(name string) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
}

func (r *registry) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != methodListTools && method != methodCallTool {
			return next(ctx, method, req)
		}
		ctx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		if method == methodListTools {
			return r.list(ctx, method, req, next)
		}
		return r.call(ctx, method, req, next)
	}
}

func (r *registry) list(ctx context.Context, method string, req mcp.Request, next mcp.MethodHandler) (mcp.Result, error) {
	ctx, caller, err := r.enter(ctx)
	if err != nil {
		return nil, err
	}
	res, err := next(ctx, method, req)
	if err != nil {
		return res, err
	}
	list, ok := res.(*mcp.ListToolsResult)
	if !ok || list == nil {
		return nil, errors.New("unexpected tool list")
	}
	visible := make([]*mcp.Tool, 0, len(list.Tools))
	for _, t := range list.Tools {
		spec, known := r.specs[t.Name]
		if !known {
			continue
		}
		show, err := spec.Visible(ctx, caller)
		if err != nil {
			r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool visibility check failed",
				slog.String("tool", t.Name), slog.String("error", err.Error()))
			return nil, errors.New("internal error")
		}
		if !show {
			continue
		}
		if spec.HiddenArgs != nil {
			hidden, err := spec.HiddenArgs(ctx, caller)
			if err != nil {
				r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool schema check failed",
					slog.String("tool", t.Name), slog.String("error", err.Error()))
				return nil, errors.New("internal error")
			}
			t = withoutArgs(t, hidden)
		}
		visible = append(visible, t)
	}
	out := *list
	out.Tools = visible
	return &out, nil
}

func (r *registry) call(ctx context.Context, method string, req mcp.Request, next mcp.MethodHandler) (res mcp.Result, err error) {
	name := ""
	if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
		name = call.Params.Name
	}
	ctx, caller, err := r.enter(ctx)
	if err != nil {
		return nil, err
	}
	spec, known := r.specs[name]
	if known {
		show, verr := spec.Visible(ctx, caller)
		if verr != nil {
			r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool visibility check failed",
				slog.String("tool", name), slog.String("error", verr.Error()))
			observeTool(name, toolFailed, 0, 0)
			return nil, errors.New("internal error")
		}
		known = show
	}
	if !known {
		observeTool(unknownToolLabel, toolUnknown, 0, 0)
		r.logger.LogAttrs(ctx, slog.LevelInfo, "mcp tool call",
			slog.String("outcome", toolUnknown), slog.String("user", caller.Username), slog.String("token", caller.TokenSlug))
		return nil, unknownTool(name)
	}

	st := &callState{}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, callStateKey{}, st), r.timeout)
	defer cancel()
	start := time.Now()
	defer func() {
		if p := recover(); p != nil {
			r.logger.LogAttrs(ctx, slog.LevelError, "mcp tool panicked",
				slog.String("tool", name), slog.Any("panic", p), slog.String("stack", string(debug.Stack())))
			st.outcome = toolPanic
			res, err = nil, errors.New("internal error")
		}
		outcome, size := classify(st, res, err)
		elapsed := time.Since(start)
		observeTool(name, outcome, elapsed, size)
		r.logger.LogAttrs(ctx, slog.LevelInfo, "mcp tool call", append([]slog.Attr{
			slog.String("tool", name), slog.String("outcome", outcome),
			slog.Duration("duration", elapsed), slog.Int("response_bytes", size),
			slog.String("user", caller.Username), slog.String("token", caller.TokenSlug),
		}, st.attrs...)...)
	}()
	return next(ctx, method, req)
}

func classify(st *callState, res mcp.Result, err error) (string, int) {
	size := 0
	result, _ := res.(*mcp.CallToolResult)
	if result != nil {
		for _, c := range result.Content {
			if text, ok := c.(*mcp.TextContent); ok {
				size += len(text.Text)
			}
		}
	}
	switch {
	case st.outcome != "":
		return st.outcome, size
	case err != nil:
		return toolInvalid, size
	case result != nil && result.IsError:
		return toolInvalid, size
	}
	return toolOK, size
}
