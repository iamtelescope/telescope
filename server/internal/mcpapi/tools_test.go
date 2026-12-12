package mcpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
)

type echoIn struct {
	Text  string `json:"text" jsonschema:"the text to send back"`
	Times int    `json:"times,omitempty" jsonschema:"how many times"`
}

var errGone = errors.New("domain: object not found")

func everyone(context.Context, model.Principal) (bool, error) { return true, nil }

func only(username string) func(context.Context, model.Principal) (bool, error) {
	return func(_ context.Context, u model.Principal) (bool, error) { return u.Username == username, nil }
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func calls(t *testing.T, tool, outcome string) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, toolCalls.WithLabelValues(tool, outcome).Write(&m))
	return m.GetCounter().GetValue()
}

func toolFixture(t *testing.T, tools ...Tool) (*fixture, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	f := newFixture(t, func(o *Options) {
		o.Tools = tools
		o.ToolTimeout = 300 * time.Millisecond
		o.Logger = slog.New(slog.NewTextHandler(logs, nil))
	})
	return f, logs
}

func echoTool(name string, visible func(context.Context, model.Principal) (bool, error)) Tool {
	return NewTool(ToolSpec{
		Name: name, Title: "Echo", Description: "Sends the text back.", ReadOnly: true, Visible: visible,
	}, func(_ context.Context, caller model.Principal, in echoIn) (string, error) {
		return caller.Username + " said " + strings.Repeat(in.Text, max(in.Times, 1)), nil
	})
}

func failingTool(name string, fail func(ctx context.Context) error, rules ...ErrorRule) Tool {
	return NewTool(ToolSpec{Name: name, Description: "Fails.", Visible: everyone, Errors: rules},
		func(ctx context.Context, _ model.Principal, _ struct{}) (string, error) {
			return "", fail(ctx)
		})
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.Len(t, res.Content, 1)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text
}

func TestTools_TheListShowsOnlyWhatTheCallerMayUse(t *testing.T) {
	f, _ := toolFixture(t,
		echoTool("for_all", everyone),
		echoTool("for_robot", only("robot")),
		echoTool("for_person", only("person")),
		echoTool("for_nobody", only("nobody")),
	)
	assert.ElementsMatch(t, []string{"for_all", "for_robot"}, toolNames(t, f.connect(t, keyToken)))
	assert.ElementsMatch(t, []string{"for_all", "for_person"}, toolNames(t, f.connect(t, oauthToken)))
}

func TestTools_AHiddenToolAnswersAsOneThatDoesNotExist(t *testing.T) {
	f, logs := toolFixture(t, echoTool("for_person", only("person")))
	session := f.connect(t, keyToken)
	before := calls(t, unknownToolLabel, toolUnknown)

	_, hidden := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "for_person", Arguments: map[string]any{"text": "x"}})
	_, absent := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "for_persom", Arguments: map[string]any{"text": "x"}})
	require.Error(t, hidden)
	require.Error(t, absent)
	assert.Equal(t, strings.Replace(absent.Error(), "for_persom", "for_person", 1), hidden.Error())
	assert.Contains(t, hidden.Error(), `unknown tool "for_person"`)
	assert.Equal(t, before+2, calls(t, unknownToolLabel, toolUnknown))
	assert.NotContains(t, logs.String(), "tool=for_persom", "a name the caller made up is not a log label")

	res, err := f.connect(t, oauthToken).CallTool(context.Background(), &mcp.CallToolParams{Name: "for_person", Arguments: map[string]any{"text": "x"}})
	require.NoError(t, err)
	assert.Equal(t, "person said x", resultText(t, res))
}

func TestTools_TheDefinitionCarriesTheSchemaAndTheMarks(t *testing.T) {
	f, _ := toolFixture(t,
		echoTool("read", everyone),
		NewTool(ToolSpec{Name: "remove", Description: "Removes.", Destructive: true, Idempotent: true, Visible: everyone},
			func(context.Context, model.Principal, struct{}) (string, error) { return "", nil }),
		NewTool(ToolSpec{Name: "add", Description: "Adds.", Visible: everyone},
			func(context.Context, model.Principal, struct{}) (string, error) { return "", nil }),
	)
	res, err := f.connect(t, keyToken).ListTools(context.Background(), nil)
	require.NoError(t, err)
	byName := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	require.Len(t, byName, 3)

	read := byName["read"]
	assert.Equal(t, "Echo", read.Title)
	assert.Equal(t, "Sends the text back.", read.Description)
	assert.True(t, read.Annotations.ReadOnlyHint)
	assert.False(t, *read.Annotations.DestructiveHint)
	assert.False(t, *read.Annotations.OpenWorldHint)
	schema, ok := read.InputSchema.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "object", schema["type"])
	assert.Equal(t, []any{"text"}, schema["required"])
	props := schema["properties"].(map[string]any)
	assert.Equal(t, "the text to send back", props["text"].(map[string]any)["description"])
	assert.Nil(t, read.OutputSchema)

	assert.False(t, byName["remove"].Annotations.ReadOnlyHint)
	assert.True(t, *byName["remove"].Annotations.DestructiveHint)
	assert.True(t, byName["remove"].Annotations.IdempotentHint)
	assert.False(t, *byName["add"].Annotations.DestructiveHint)
	assert.False(t, byName["add"].Annotations.IdempotentHint)
}

func TestTools_ACallGetsTheCallerAndTheTypedArguments(t *testing.T) {
	f, logs := toolFixture(t, echoTool("echo", everyone))
	session := f.connect(t, oauthToken)
	before := calls(t, "echo", toolOK)

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "ab", "times": 2}})
	require.NoError(t, err)
	assert.False(t, res.IsError)
	assert.Equal(t, "person said abab", resultText(t, res))
	assert.Nil(t, res.StructuredContent)
	assert.Equal(t, before+1, calls(t, "echo", toolOK))

	line := logs.String()
	assert.Contains(t, line, `msg="mcp tool call"`)
	assert.Contains(t, line, "tool=echo")
	assert.Contains(t, line, "outcome=ok")
	assert.Contains(t, line, "response_bytes=16")
	assert.Contains(t, line, "user=person")
	assert.Contains(t, line, "token=person-token")
	assert.NotContains(t, line, "abab", "the log line holds no arguments and no result")
}

func TestTools_ArgumentsThatDoNotFitAreRefusedBeforeTheTool(t *testing.T) {
	called := false
	f, _ := toolFixture(t, NewTool(ToolSpec{Name: "echo", Description: "Echo.", Visible: everyone},
		func(_ context.Context, _ model.Principal, in echoIn) (string, error) {
			called = true
			return in.Text, nil
		}))
	session := f.connect(t, keyToken)
	before := calls(t, "echo", toolInvalid)
	for name, args := range map[string]map[string]any{
		"a missing field":  {},
		"a wrong type":     {"text": 5},
		"an unknown field": {"text": "a", "sql": "drop"},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo", Arguments: args})
		refused := err != nil || (res != nil && res.IsError)
		assert.True(t, refused, name)
	}
	assert.False(t, called)
	assert.Equal(t, before+3, calls(t, "echo", toolInvalid))
}

func TestTools_AnErrorBecomesTextTheModelCanUse(t *testing.T) {
	quota := &guardrailsdomain.QuotaError{
		Resource: guardrailsdomain.Resource{Kind: guardrailsdomain.ResourceSystem},
		Counter:  guardrailsdomain.CounterMCPRatePerUser, Limit: 3, Period: time.Minute, RetryAfter: time.Second,
	}
	cases := map[string]struct {
		err     error
		want    string
		outcome string
	}{
		"a refusal of the tool": {Refuse("Source %q has no column %q.", "app", "lvl"), `Source "app" has no column "lvl".`, toolRefused},
		"a domain error":        {errors.Join(errors.New("wrapped"), errGone), "There is no such source, or this connection may not read it.", toolRefused},
		"a limit":               {quota, quota.Error(), toolRefused},
		"anything else":         {errors.New("pq: password authentication failed for user telescope at 10.0.0.5"), messageInternal, toolFailed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, logs := toolFixture(t, failingTool("fail", func(context.Context) error { return tc.err },
				ErrorRule{Match: Is(errGone), Message: "There is no such source, or this connection may not read it."}))
			before := calls(t, "fail", tc.outcome)
			res, err := f.connect(t, keyToken).CallTool(context.Background(), &mcp.CallToolParams{Name: "fail"})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Equal(t, tc.want, resultText(t, res))
			assert.Equal(t, before+1, calls(t, "fail", tc.outcome))
			if tc.outcome == toolFailed {
				assert.Contains(t, logs.String(), "password authentication failed", "the cause is in the server log")
			}
		})
	}
}

func TestTools_ACallThatRunsTooLongIsStopped(t *testing.T) {
	stopped := make(chan struct{})
	f, _ := toolFixture(t, failingTool("slow", func(ctx context.Context) error {
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}))
	before := calls(t, "slow", toolTimeout)
	start := time.Now()
	res, err := f.connect(t, keyToken).CallTool(context.Background(), &mcp.CallToolParams{Name: "slow"})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.True(t, res.IsError)
	assert.Contains(t, resultText(t, res), "ran longer than 300ms and was stopped")
	<-stopped
	assert.Equal(t, before+1, calls(t, "slow", toolTimeout))
}

func TestTools_AClientThatGoesAwayStopsTheTool(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)
	f := newFixture(t, func(o *Options) {
		o.ToolTimeout = time.Minute
		o.Tools = []Tool{failingTool("wait", func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			stopped <- context.Cause(ctx)
			return ctx.Err()
		})}
	})
	session := f.connect(t, keyToken)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "wait"})
		done <- err
	}()
	<-started
	cancel()
	select {
	case cause := <-stopped:
		assert.NotErrorIs(t, cause, context.DeadlineExceeded)
	case <-time.After(10 * time.Second):
		t.Fatal("the tool was not stopped when the client went away")
	}
	require.Error(t, <-done)
}

func TestTools_APanicIsAnErrorAndTheServerGoesOn(t *testing.T) {
	f, logs := toolFixture(t,
		NewTool(ToolSpec{Name: "boom", Description: "Panics.", Visible: everyone},
			func(context.Context, model.Principal, struct{}) (string, error) { panic("secret state 12345") }),
		echoTool("echo", everyone),
	)
	session := f.connect(t, keyToken)
	before := calls(t, "boom", toolPanic)

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "boom"})
	if err == nil {
		require.True(t, res.IsError)
		assert.NotContains(t, resultText(t, res), "12345")
	} else {
		assert.NotContains(t, err.Error(), "12345")
		assert.NotContains(t, err.Error(), "goroutine")
	}
	assert.Equal(t, before+1, calls(t, "boom", toolPanic))
	assert.Contains(t, logs.String(), "secret state 12345", "the panic and its stack are in the server log")

	ok, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
	require.NoError(t, err)
	assert.Equal(t, "robot said x", resultText(t, ok))
}

func TestTools_AFailedVisibilityCheckShowsNothing(t *testing.T) {
	f, _ := toolFixture(t, echoTool("echo", func(context.Context, model.Principal) (bool, error) {
		return false, errors.New("database is away: secret")
	}))
	session := f.connect(t, keyToken)
	_, err := session.ListTools(context.Background(), nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	_, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "x"}})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
}

func TestTools_AToolNeedsAVisibilityCheckAndAUniqueName(t *testing.T) {
	assert.Panics(t, func() {
		newFixture(t, func(o *Options) {
			o.Tools = []Tool{NewTool(ToolSpec{Name: "open", Description: "x"},
				func(context.Context, model.Principal, struct{}) (string, error) { return "", nil })}
		})
	})
	assert.Panics(t, func() {
		newFixture(t, func(o *Options) { o.Tools = []Tool{echoTool("twice", everyone), echoTool("twice", everyone)} })
	})
}

func TestTools_TheNameOfTheToolInTheHeaderMustMatchTheBody(t *testing.T) {
	f, _ := toolFixture(t, echoTool("echo", everyone), echoTool("for_person", only("person")))
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"for_person","arguments":{"text":"x"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	resp, text := f.do(t, call{token: keyToken, body: body, headers: map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "echo"}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, text)
	assert.NotContains(t, text, "robot said")
}

func TestTools_AnUnknownToolOnTheWire(t *testing.T) {
	f, _ := toolFixture(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nothing","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	resp, text := f.do(t, call{token: keyToken, body: body, headers: map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "nothing"}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, text, `"code":-32602`)
	assert.Contains(t, text, `unknown tool \"nothing\"`)
	assert.NotContains(t, text, `"result"`)
}

type preparedKey struct{}

func TestTools_ThePreparationRunsOnceAndItsValueReachesTheChecksAndTheTool(t *testing.T) {
	var mu sync.Mutex
	runs := 0
	f := newFixture(t, func(o *Options) {
		o.PrepareTools = func(ctx context.Context, caller model.Principal) (context.Context, error) {
			mu.Lock()
			runs++
			mu.Unlock()
			return context.WithValue(ctx, preparedKey{}, "for "+caller.Username), nil
		}
		o.Tools = []Tool{NewTool(ToolSpec{
			Name: "prepared", Description: "x",
			Visible: func(ctx context.Context, _ model.Principal) (bool, error) {
				return ctx.Value(preparedKey{}) == "for robot", nil
			},
		}, func(ctx context.Context, _ model.Principal, _ struct{}) (string, error) {
			return ctx.Value(preparedKey{}).(string), nil
		})}
	})
	session := f.connect(t, keyToken)
	assert.Equal(t, []string{"prepared"}, toolNames(t, session))
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "prepared"})
	require.NoError(t, err)
	assert.Equal(t, "for robot", resultText(t, res))
	mu.Lock()
	assert.Equal(t, 2, runs, "once for the list and once for the call")
	mu.Unlock()
	assert.Empty(t, toolNames(t, f.connect(t, oauthToken)))
}

func TestTools_AFailedPreparationShowsNothingAndRunsNothing(t *testing.T) {
	called := false
	f := newFixture(t, func(o *Options) {
		o.PrepareTools = func(ctx context.Context, _ model.Principal) (context.Context, error) {
			return ctx, errors.New("database is away: secret")
		}
		o.Tools = []Tool{NewTool(ToolSpec{Name: "any", Description: "x", Visible: everyone},
			func(context.Context, model.Principal, struct{}) (string, error) {
				called = true
				return "", nil
			})}
	})
	session := f.connect(t, keyToken)
	_, err := session.ListTools(context.Background(), nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	_, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "any"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
	assert.False(t, called)
}

func TestTools_ThePreparationAndTheListWorkUnderTheSameDeadline(t *testing.T) {
	f := newFixture(t, func(o *Options) {
		o.ToolTimeout = 50 * time.Millisecond
		o.PrepareTools = func(ctx context.Context, _ model.Principal) (context.Context, error) {
			<-ctx.Done()
			return ctx, ctx.Err()
		}
		o.Tools = []Tool{NewTool(ToolSpec{Name: "any", Description: "x", Visible: everyone},
			func(context.Context, model.Principal, struct{}) (string, error) { return "", nil })}
	})
	session := f.connect(t, keyToken)
	done := make(chan error, 2)
	go func() {
		_, err := session.ListTools(context.Background(), nil)
		done <- err
	}()
	go func() {
		_, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "any"})
		done <- err
	}()
	for range 2 {
		select {
		case err := <-done:
			require.Error(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("a preparation that hangs holds the request for ever")
		}
	}
}

func TestTools_AnAnswerOverTheLimitIsRefusedWhole(t *testing.T) {
	f := newFixture(t, func(o *Options) {
		o.MaxResponseBytes = 100
		o.Tools = []Tool{NewTool(ToolSpec{Name: "big", Description: "x", Visible: everyone},
			func(_ context.Context, _ model.Principal, in echoIn) (string, error) {
				return strings.Repeat("a", in.Times), nil
			})}
	})
	session := f.connect(t, keyToken)
	fits, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "big", Arguments: map[string]any{"text": "", "times": 100}})
	require.NoError(t, err)
	assert.False(t, fits.IsError)

	over, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "big", Arguments: map[string]any{"text": "", "times": 101}})
	require.NoError(t, err)
	assert.True(t, over.IsError)
	assert.Equal(t, "The answer is 101 bytes, and the limit is 100. Ask for less: a smaller limit, a narrower filter or fewer fields.", resultText(t, over))
}

func TestTools_SharedDomainErrorsHaveTheirOwnText(t *testing.T) {
	notCovered := &rbac.NotCoveredError{Role: "tlsc-owner", Missing: []string{"edit"}}
	cases := map[string]struct {
		err  error
		want string
	}{
		"a bad list argument":     {listing.Invalid("limit", "must not be negative"), "The argument limit is not valid: must not be negative."},
		"a role above the caller": {notCovered, notCovered.Error()},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, _ := toolFixture(t, failingTool("fail", func(context.Context) error { return tc.err }))
			res, err := f.connect(t, keyToken).CallTool(context.Background(), &mcp.CallToolParams{Name: "fail"})
			require.NoError(t, err)
			assert.True(t, res.IsError)
			assert.Equal(t, tc.want, resultText(t, res))
		})
	}
}
