package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/mcp"
)

type reply struct {
	ID     json.RawMessage `json:"id"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Tools           []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func serve(t *testing.T, s *mcp.Server, lines ...string) []reply {
	t.Helper()
	var out strings.Builder
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var replies []reply
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		var r reply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("bad JSON %q: %v", sc.Text(), err)
		}
		replies = append(replies, r)
	}
	return replies
}

// source puts code on lines 5 to 7, where the recorded report has mutants.
const source = "package x\n\n// Total applies the discount.\nfunc Total(q int, p float64) float64 {\n\tt := float64(q) * p\n\tif q >= 10 {\n\t\tt = t * 0.9\n\t}\n\treturn t\n}\n"

func server(t *testing.T, exec engine.Executor) *mcp.Server {
	root := enginetest.Repo(t, map[string]string{"go.mod": "module x\n"}, map[string]string{"a.go": source})
	return &mcp.Server{Root: root, Exec: exec, Git: diffscope.ExecGit{}, Log: io.Discard,
		ResolveBase: func(_ context.Context, _, base string) (string, error) {
			if base == "" {
				return "main", nil
			}
			if base == "bad" {
				return "", errors.New("no such base")
			}
			return base, nil
		}}
}

func TestProtocol(t *testing.T) {
	replies := serve(t, server(t, &enginetest.Exec{}),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		``,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":"three","method":"ping"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		`not json`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":"bad"}`,
	)
	if len(replies) != 6 {
		t.Fatalf("got %d replies, want 6 (the notification gets none)", len(replies))
	}
	if replies[0].Result.ProtocolVersion != mcp.ProtocolVersion {
		t.Errorf("initialize = %+v", replies[0])
	}
	var names []string
	for _, tool := range replies[1].Result.Tools {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "mutation_check,mutation_verify" {
		t.Errorf("tools = %v", names)
	}
	if string(replies[2].ID) != `"three"` || replies[2].Error != nil {
		t.Errorf("ping = %+v", replies[2])
	}
	if replies[3].Error == nil || replies[3].Error.Code != -32601 {
		t.Errorf("unknown method = %+v", replies[3])
	}
	if replies[4].Error == nil || replies[4].Error.Code != -32700 {
		t.Errorf("parse error = %+v", replies[4])
	}
	if replies[5].Error == nil || replies[5].Error.Code != -32602 {
		t.Errorf("invalid params = %+v", replies[5])
	}
}

func TestToolCalls(t *testing.T) {
	report := enginetest.ReadFile(t, "../engines/gremlins/testdata/report.json")
	exec := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, enginetest.Arg(c.Args, "--output"), []byte(strings.ReplaceAll(string(report), "pricing.go", "a.go")))
		return engine.Outcome{}, nil
	}
	s := server(t, exec)
	replies := serve(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mutation_verify","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mutation_check","arguments":{"engines":"go"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"mutation_verify","arguments":{"engines":"go"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"mutation_check","arguments":{"base":"bad"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"mutation_check","arguments":{"engines":"cobol"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"mutation_check","arguments":{"base":"missing-ref"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"mutation_verify","arguments":{"engines":"python"}}}`,
	)
	text := func(i int) string { return replies[i].Result.Content[0].Text }
	if !replies[0].Result.IsError || !strings.Contains(text(0), "no baseline") {
		t.Errorf("verify before check: %+v", replies[0])
	}
	if replies[1].Result.IsError || !strings.Contains(text(1), "## Instructions for the coding agent") {
		t.Errorf("check: %s", text(1))
	}
	if replies[2].Result.IsError || !strings.Contains(text(2), "Re-check failed") {
		t.Errorf("verify: %s", text(2))
	}
	for i, want := range map[int]string{3: "no such base", 4: "unknown engine", 5: "unknown tool", 6: "missing-ref", 7: "Re-check failed"} {
		if !replies[i].Result.IsError || !strings.Contains(text(i), want) {
			t.Errorf("reply %d: %+v", i, replies[i])
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestServeStopsOnWriteError(t *testing.T) {
	s := &mcp.Server{}
	for _, in := range []string{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, `garbage`} {
		if err := s.Serve(context.Background(), strings.NewReader(in+"\n"), failingWriter{}); err == nil {
			t.Errorf("%q: no error when stdout is closed", in)
		}
	}
}
