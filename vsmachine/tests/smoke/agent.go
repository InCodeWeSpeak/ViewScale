package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
)

// ---- MCP over HTTP ----
//
// An agent's calls, made the way an agent's client makes them: JSON-RPC posted
// to the endpoint with its bearer token.

var rpcID atomic.Int64

func mcpPath() string { return "/api/mcp" }

// windows holds the MCP session each window of a token is on: made by
// initialize the first time the window calls, and named in Mcp-Session-Id on
// every call after, as an agent's client does.
var windows sync.Map // bearer, NUL, window: the session id

// inWindow is the same token in another chat window: its own MCP session, and
// so its own hold.
func (c caller) inWindow(name string) caller {
	c.window = name
	return c
}

// mcpSession is the window's MCP session id, initializing one if it has none.
// An initialize that is refused is answered as it came, for the caller to
// read as the answer to its own call.
func (c caller) mcpSession() (string, answer, error) {
	key := c.bearer + "\x00" + c.window
	if id, ok := windows.Load(key); ok {
		return id.(string), answer{}, nil
	}
	a, err := c.do("POST", mcpPath(), map[string]any{"jsonrpc": "2.0", "id": rpcID.Add(1), "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "smoke", "version": "1"}}})
	if err != nil || a.status != 200 {
		return "", a, err
	}
	id := a.header.Get("Mcp-Session-Id")
	if id == "" {
		return "", a, fmt.Errorf("initialize as %s named no Mcp-Session-Id", c.who)
	}
	// Checks run at once can each make one for the same window, and a window
	// is one session: the first kept is the one they all use, or a hold made on
	// one would be missing from the next call.
	kept, _ := windows.LoadOrStore(key, id)
	return kept.(string), a, nil
}

// rpc is one JSON-RPC call, answered as it came, on the window's MCP session.
func (c caller) rpc(method string, params any) (answer, error) {
	call := map[string]any{"jsonrpc": "2.0", "id": rpcID.Add(1), "method": method}
	if params != nil {
		call["params"] = params
	}
	id, refused, err := c.mcpSession()
	if err != nil || id == "" {
		return refused, err
	}
	return c.do("POST", mcpPath(), call, "Mcp-Session-Id", id)
}

// toolRefusal is a tool's answer when it is a refusal: its words.
type toolRefusal string

func (t toolRefusal) Error() string { return string(t) }

// tool calls one tool and answers what it answered. A refusal is a
// toolRefusal carrying the words, anything else that went wrong a plain error.
func (c caller) tool(name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	a, err := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	if a.status != 200 {
		return nil, fmt.Errorf("%s as %s answered %d: %s", name, c.who, a.status, a.said())
	}
	var envelope struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(a.raw, &envelope); err != nil || len(envelope.Result.Content) == 0 {
		return nil, fmt.Errorf("%s as %s answered %.200s", name, c.who, a.raw)
	}
	first := envelope.Result.Content[0]
	if first.Type == "image" {
		return map[string]any{"image": true}, nil
	}
	out := map[string]any{}
	json.Unmarshal([]byte(first.Text), &out)
	if envelope.Result.IsError {
		said, _ := out["error"].(string)
		return out, toolRefusal(said)
	}
	return out, nil
}

// toolRefused is a tool call that must be refused in these words.
func (c caller) toolRefused(words, name string, args map[string]any) error {
	_, err := c.tool(name, args)
	if r, ok := err.(toolRefusal); ok {
		if string(r) != words {
			return fmt.Errorf("%s %v as %s refused %q, wanted %q", name, args, c.who, string(r), words)
		}
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s %v as %s was done, wanted it refused %q", name, args, c.who, words)
}

// toolDone is a tool call that must be done.
func (c caller) toolDone(name string, args map[string]any) (map[string]any, error) {
	out, err := c.tool(name, args)
	if r, ok := err.(toolRefusal); ok {
		return out, fmt.Errorf("%s %v as %s refused %q", name, args, c.who, string(r))
	}
	return out, err
}
