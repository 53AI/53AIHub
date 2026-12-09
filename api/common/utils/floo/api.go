package floo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// FlooApi is a client for Floo's remote MCP server.
//
// Floo (https://getfloo.com) lets you build and run production web apps with
// your agent: hosting, Postgres, auth, scheduled jobs and storage, managed
// through MCP. Its MCP server is a remote Streamable HTTP endpoint at
// https://api.getfloo.com/mcp and authenticates with the user's Floo API key
// as a Bearer token (the FLOO_KEY value). Docs:
// https://getfloo.com/docs/guides/mcp
type FlooApi struct {
	BaseUrl   string
	AuthToken string

	sessionID string
	nextID    atomic.Int64
}

// Tool is one entry of an MCP tools/list response.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// CallToolResult is the result payload of an MCP tools/call response.
type CallToolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
	} `json:"content,omitempty"`
	IsError bool `json:"isError,omitempty"`
}

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// GetMcpURL returns the Streamable HTTP endpoint of the Floo MCP server.
func (a *FlooApi) GetMcpURL() string {
	base := strings.TrimSuffix(a.BaseUrl, "/")
	if base == "" {
		base = "https://api.getfloo.com"
	}
	return base + "/mcp"
}

func (a *FlooApi) doRPC(method string, params interface{}, notify bool) (*rpcResponse, error) {
	reqBody := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	if !notify {
		reqBody.ID = a.nextID.Add(1)
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", a.GetMcpURL(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.AuthToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if a.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", a.sessionID)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		a.sessionID = sid
	}

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("Floo MCP request failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	if notify {
		return nil, nil
	}

	payload := extractJSONPayload(respBody, resp.Header.Get("Content-Type"))
	var result rpcResponse
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, err
	}
	if result.Error != nil {
		return nil, fmt.Errorf("Floo MCP error %d: %s", result.Error.Code, result.Error.Message)
	}
	return &result, nil
}

// extractJSONPayload returns the JSON-RPC message from a Streamable HTTP
// response body, which is either plain JSON or an SSE stream of data: lines.
func extractJSONPayload(body []byte, contentType string) []byte {
	if !strings.Contains(contentType, "text/event-stream") {
		return body
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			return []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return body
}

// Initialize performs the MCP initialize handshake and sends the
// notifications/initialized notification, as required by the MCP protocol
// before tools/list or tools/call.
func (a *FlooApi) Initialize() error {
	params := map[string]interface{}{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]interface{}{},
		"clientInfo": map[string]interface{}{
			"name":    "53AIHub",
			"version": "1.0.0",
		},
	}
	if _, err := a.doRPC("initialize", params, false); err != nil {
		return err
	}
	_, err := a.doRPC("notifications/initialized", nil, true)
	return err
}

// ListTools returns the tools exposed by the Floo MCP server.
func (a *FlooApi) ListTools() ([]Tool, error) {
	if err := a.Initialize(); err != nil {
		return nil, err
	}

	resp, err := a.doRPC("tools/list", map[string]interface{}{}, false)
	if err != nil {
		return nil, err
	}

	var result struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, err
	}
	return result.Tools, nil
}

// CallTool invokes one tool on the Floo MCP server by name.
func (a *FlooApi) CallTool(name string, arguments map[string]interface{}) (*CallToolResult, error) {
	if err := a.Initialize(); err != nil {
		return nil, err
	}

	params := map[string]interface{}{
		"name":      name,
		"arguments": arguments,
	}
	resp, err := a.doRPC("tools/call", params, false)
	if err != nil {
		return nil, err
	}

	var result CallToolResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
