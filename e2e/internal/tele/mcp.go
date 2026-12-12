package tele

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// MCPProtocolVersion is the one revision of the protocol the server speaks.
const MCPProtocolVersion = "2026-07-28"

// MCPCall is one request to the MCP endpoint, written by hand: the suite
// checks what is on the wire, so it does not go through a client library that
// would hide a missing header or a wrong status.
type MCPCall struct {
	// HTTPMethod is POST when empty.
	HTTPMethod string
	// Method is the protocol method, server/discover when empty.
	Method string
	// Tool is the tool that a tools/call names; it is also sent in the
	// Mcp-Name header, as the protocol requires.
	Tool string
	// Arguments are the arguments of the tool; none when nil.
	Arguments map[string]any
	// Token is sent as a Bearer token when it is not empty.
	Token string
	// Headers are set last, so they can replace the defaults. An empty value
	// removes the header.
	Headers map[string]string
}

// MCPAnswer is what came back.
type MCPAnswer struct {
	Status int
	Header http.Header
	Body   []byte
	// Result is the JSON-RPC result, when the body has one.
	Result json.RawMessage
}

// MCP sends one call to <base>/mcp.
func MCP(ctx context.Context, base string, call MCPCall) (MCPAnswer, error) {
	if call.HTTPMethod == "" {
		call.HTTPMethod = http.MethodPost
	}
	if call.Method == "" {
		call.Method = "server/discover"
	}
	params := map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    MCPProtocolVersion,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "telescope-e2e", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}}
	if call.Tool != "" {
		params["name"] = call.Tool
		params["arguments"] = map[string]any{}
		if call.Arguments != nil {
			params["arguments"] = call.Arguments
		}
	}
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": call.Method, "params": params})
	if err != nil {
		return MCPAnswer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, call.HTTPMethod, base+"/mcp", bytes.NewReader(payload))
	if err != nil {
		return MCPAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", MCPProtocolVersion)
	req.Header.Set("Mcp-Method", call.Method)
	if call.Tool != "" {
		req.Header.Set("Mcp-Name", call.Tool)
	}
	if call.Token != "" {
		req.Header.Set("Authorization", "Bearer "+call.Token)
	}
	for name, value := range call.Headers {
		if value == "" {
			req.Header.Del(name)
			continue
		}
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return MCPAnswer{}, fmt.Errorf("%s %s/mcp: %w", call.HTTPMethod, base, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return MCPAnswer{}, err
	}
	answer := MCPAnswer{Status: resp.StatusCode, Header: resp.Header, Body: body}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		answer.Result = envelope.Result
	}
	return answer, nil
}

// ToolText returns the text a tool answered with, and whether the tool marked
// it as an error. It fails when the answer is not a tool result at all: a
// protocol error, or an HTTP status that is not 200.
func (a MCPAnswer) ToolText() (string, bool, error) {
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if a.Status != http.StatusOK || a.Result == nil {
		return "", false, fmt.Errorf("not a tool result: %d %.300q", a.Status, a.Body)
	}
	if err := json.Unmarshal(a.Result, &result); err != nil {
		return "", false, fmt.Errorf("decode tool result: %w", err)
	}
	if len(result.Content) != 1 || result.Content[0].Type != "text" {
		return "", false, fmt.Errorf("a tool result with one text part was expected: %.300q", a.Result)
	}
	return result.Content[0].Text, result.IsError, nil
}
