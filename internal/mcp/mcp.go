// Package mcp serves the check and the re-check as tools over the Model
// Context Protocol, so a coding agent can call them directly instead of
// running a shell command and reading files.
//
// The transport is newline-delimited JSON-RPC 2.0 on stdin/stdout, the MCP
// "stdio" transport. Only the methods an MCP client needs for tools are
// implemented: initialize, ping, tools/list and tools/call.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engines"
	"github.com/visparashar/catchcheck/internal/loop"
	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/report"
)

// ProtocolVersion is the MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

// Server answers MCP requests.
type Server struct {
	Root        string
	Exec        engine.Executor
	Git         diffscope.Git
	Log         io.Writer // engine output goes here, never to stdout
	ResolveBase func(ctx context.Context, root, base string) (string, error)
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	codeParse          = -32700
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// Serve reads requests from in and writes responses to out until in closes.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if err := enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error"}}); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification, such as notifications/initialized
		}
		result, rerr := s.handle(ctx, req)
		if err := enc.Encode(response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) handle(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": meta.Name, "version": meta.Version},
			"instructions": "Call mutation_check after writing code and tests. Fix every escaped mutant by adding or " +
				"strengthening tests, never by editing production code, then call mutation_verify. If no test can catch a " +
				"mutant, add its key and the reason to " + meta.AcceptedFile + " and tell the user, who has to agree.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": tools()}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{codeInvalidParams, "invalid params"}
		}
		text, isErr := s.call(ctx, p.Name, p.Arguments)
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": isErr,
		}, nil
	}
	return nil, &rpcError{codeMethodNotFound, "method not found: " + req.Method}
}

func tools() []map[string]any {
	engineArg := map[string]any{"type": "string", "description": "Comma-separated engines or languages (default: all): " + strings.Join(engines.Names(), ", ")}
	return []map[string]any{
		{
			"name": "mutation_check",
			"description": "Run mutation testing on the lines changed since a base branch. Returns the mutants the " +
				"tests missed, each with the code, the change, why the tests missed it and the test to add. Saves a baseline for mutation_verify.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":    map[string]any{"type": "string", "description": "Git ref to compare with (default: origin/main or similar)"},
					"engines": engineArg,
				},
			},
		},
		{
			"name": "mutation_verify",
			"description": "Re-run the last mutation_check and report which escaped mutants the new tests now catch. " +
				"Passes only when every one is caught, or accepted with a reason in " + meta.AcceptedFile + ", and no new " +
				"mutant escapes. Code that was changed or removed to make a mutant disappear does not pass.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"engines": engineArg},
			},
		},
	}
}

// call runs a tool and returns its text and whether it is an error result.
func (s *Server) call(ctx context.Context, name string, args map[string]any) (string, bool) {
	str := func(k string) string {
		v, _ := args[k].(string)
		return v
	}
	var list []string
	if e := str("engines"); e != "" {
		list = strings.Split(e, ",")
	}
	es, err := engines.Select(list)
	if err != nil {
		return err.Error(), true
	}
	opts := loop.Options{Root: s.Root, Engines: es, Exec: s.Exec, Git: s.Git, Log: s.Log}
	switch name {
	case "mutation_check":
		base, err := s.ResolveBase(ctx, s.Root, str("base"))
		if err != nil {
			return err.Error(), true
		}
		opts.Base = base
		r, err := loop.Run(ctx, opts)
		if err != nil {
			return err.Error(), true
		}
		return report.Markdown(r), r.Failed()
	case "mutation_verify":
		v, err := loop.Verify(ctx, opts)
		if err != nil {
			return err.Error(), true
		}
		return report.VerifyMarkdown(v), v.Current.Failed()
	}
	return fmt.Sprintf("unknown tool %q", name), true
}
