package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raven-clown/mcp-go-next/jsonrpc"
	"github.com/raven-clown/mcp-go-next/protocol"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

type weatherArgs struct {
	City  string `json:"city" jsonschema:"description=City name"`
	Units string `json:"units,omitempty" jsonschema:"enum=metric|imperial"`
}

type weatherOut struct {
	City  string  `json:"city"`
	TempC float64 `json:"tempC"`
}

type countArgs struct {
	N int `json:"n"`
}

func weather(_ context.Context, _ *Request, in weatherArgs) (weatherOut, error) {
	return weatherOut{City: in.City, TempC: 21.5}, nil
}

func echo(_ context.Context, _ *Request, in countArgs) (countArgs, error) {
	return in, nil
}

// callTool sends tools/call through HandleMessage. args is raw JSON, or "" to leave arguments out.
// It returns the result and the raw result bytes, or the JSON-RPC error code.
func callTool(t *testing.T, s *Server, name, args string) (*protocol.CallToolResult, []byte, int) {
	t.Helper()
	nameJSON, err := json.Marshal(name)
	if err != nil {
		t.Fatal(err)
	}
	params := `{"_meta":` + testMeta + `,"name":` + string(nameJSON)
	if args != "" {
		params += `,"arguments":` + args
	}
	params += `}`
	msg := &jsonrpc.Message{ID: idOf(1), Method: protocol.MethodToolsCall, Params: json.RawMessage(params)}
	resp := HandleMessage(context.Background(), s, msg, nil, nil)
	if resp == nil {
		t.Fatal("no response")
	}
	if resp.Error != nil {
		return nil, nil, resp.Error.Code
	}
	var res protocol.CallToolResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		t.Fatal(err)
	}
	return &res, resp.Result, 0
}

func textOf(t *testing.T, res *protocol.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("want one content block, got %d", len(res.Content))
	}
	tc, ok := res.Content[0].(protocol.TextContent)
	if !ok {
		t.Fatalf("content is %T, want TextContent", res.Content[0])
	}
	return tc.Text
}

// listToolsRaw returns the result of tools/list as bytes.
func listToolsRaw(t *testing.T, s *Server) []byte {
	t.Helper()
	msg := &jsonrpc.Message{ID: idOf(1), Method: protocol.MethodToolsList, Params: json.RawMessage(`{"_meta":` + testMeta + `}`)}
	resp := HandleMessage(context.Background(), s, msg, nil, nil)
	if resp == nil || resp.Error != nil {
		t.Fatalf("tools/list failed: %+v", resp)
	}
	return resp.Result
}

// toolJSON returns the entry of tools/list for one tool name, as raw JSON.
func toolJSON(t *testing.T, s *Server, name string) map[string]json.RawMessage {
	t.Helper()
	var res struct {
		Tools []map[string]json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(listToolsRaw(t, s), &res); err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		var n string
		if err := json.Unmarshal(tool["name"], &n); err != nil {
			t.Fatal(err)
		}
		if n == name {
			return tool
		}
	}
	t.Fatalf("tool %q not listed", name)
	return nil
}

func TestAddToolSchemas(t *testing.T) {
	yes := true
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "Current weather for a city.", weather,
		WithTitle("Weather"),
		WithAnnotations(protocol.ToolAnnotations{ReadOnlyHint: &yes}),
		WithToolMeta("io.example/owner", "weather-team"))
	AddTool(s, "echo", "Return the number.", echo)

	var indented bytes.Buffer
	if err := json.Indent(&indented, listToolsRaw(t, s), "", "  "); err != nil {
		t.Fatal(err)
	}
	indented.WriteByte('\n')

	path := filepath.Join("testdata", "tools", "tools_list.golden.json")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, indented.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if !bytes.Equal(indented.Bytes(), want) {
		t.Errorf("tools/list differs from %s; run with -update after checking the change\n%s", path, indented.String())
	}
}

func TestCallToolStructured(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", weather)

	res, _, code := callTool(t, s, "weather", `{"city":"Bangkok"}`)
	if code != 0 || res.IsError {
		t.Fatalf("code %d, isError %v", code, res != nil && res.IsError)
	}
	want := `{"city":"Bangkok","tempC":21.5}`
	if string(res.StructuredContent) != want {
		t.Errorf("structuredContent = %s, want %s", res.StructuredContent, want)
	}
	if got := textOf(t, res); got != want {
		t.Errorf("text = %s, want %s", got, want)
	}
}

func TestCallToolValidationError(t *testing.T) {
	calls := 0
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", func(ctx context.Context, req *Request, in weatherArgs) (weatherOut, error) {
		calls++
		return weather(ctx, req, in)
	})

	res, _, code := callTool(t, s, "weather", `{"units":"metric"}`)
	if code != 0 {
		t.Fatalf("validation failure should be an isError result, got code %d", code)
	}
	if !res.IsError {
		t.Fatal("isError is false")
	}
	if got := textOf(t, res); !strings.HasPrefix(got, "invalid arguments: ") || !strings.Contains(got, `"city"`) {
		t.Errorf("text = %q, want it to name the missing city", got)
	}
	if calls != 0 {
		t.Errorf("handler ran %d times on invalid arguments", calls)
	}
}

func TestCallToolDecodeError(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "echo", "", echo)

	res, _, code := callTool(t, s, "echo", `{"n":1e30}`)
	if code != 0 || !res.IsError {
		t.Fatalf("out-of-range number should be an isError result, got code %d, isError %v", code, res != nil && res.IsError)
	}
	if got := textOf(t, res); !strings.HasPrefix(got, "invalid arguments: ") {
		t.Errorf("text = %q", got)
	}
}

func TestCallToolNullArguments(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", weather)

	for _, args := range []string{"", "null", " null "} {
		res, _, code := callTool(t, s, "weather", args)
		if code != 0 || res == nil || !res.IsError {
			t.Errorf("arguments %q: code %d, want an isError result", args, code)
			continue
		}
		if got := textOf(t, res); !strings.Contains(got, `"city"`) {
			t.Errorf("arguments %q: text = %q, want the missing city named", args, got)
		}
	}
}

func TestCallToolUnknown(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	_, _, code := callTool(t, s, "nope", `{}`)
	if code != jsonrpc.CodeInvalidParams {
		t.Errorf("code = %d, want %d", code, jsonrpc.CodeInvalidParams)
	}
}

func TestToolErrorVsProtocolError(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantText string
	}{
		{name: "plain error", err: errors.New("disk full"), wantText: "disk full"},
		{name: "wrapped plain error", err: fmt.Errorf("lookup: %w", errors.New("timeout")), wantText: "lookup: timeout"},
		{name: "protocol error", err: &Error{Code: jsonrpc.CodeInvalidParams, Message: "bad city"}, wantCode: jsonrpc.CodeInvalidParams},
		{name: "wrapped protocol error", err: fmt.Errorf("check: %w", ErrInvalidParams("no such city")), wantCode: jsonrpc.CodeInvalidParams},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(Info{Name: "t", Version: "1"})
			AddTool(s, "weather", "", func(context.Context, *Request, weatherArgs) (weatherOut, error) {
				return weatherOut{}, tc.err
			})
			res, _, code := callTool(t, s, "weather", `{"city":"x"}`)
			if tc.wantCode != 0 {
				if code != tc.wantCode {
					t.Errorf("code = %d, want %d", code, tc.wantCode)
				}
				return
			}
			if code != 0 || !res.IsError {
				t.Fatalf("want isError result, got code %d", code)
			}
			if got := textOf(t, res); got != tc.wantText {
				t.Errorf("text = %q, want %q", got, tc.wantText)
			}
		})
	}
}

func TestCallToolResultPassThrough(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "custom", "", func(_ context.Context, _ *Request, in weatherArgs) (*protocol.CallToolResult, error) {
		if in.City == "nil" {
			return nil, nil
		}
		return &protocol.CallToolResult{IsError: true, Content: protocol.ContentList{protocol.TextContent{Text: "custom"}}}, nil
	})

	res, _, _ := callTool(t, s, "custom", `{"city":"x"}`)
	if !res.IsError || textOf(t, res) != "custom" {
		t.Errorf("result was not passed through: %+v", res)
	}
	_, raw, _ := callTool(t, s, "custom", `{"city":"nil"}`)
	if !bytes.Contains(raw, []byte(`"content":[]`)) {
		t.Errorf("nil result should encode empty content, got %s", raw)
	}
	if _, ok := toolJSON(t, s, "custom")["outputSchema"]; ok {
		t.Error("a *protocol.CallToolResult output must not have an outputSchema")
	}
}

func TestAddToolOutputSchema(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", weather)
	if _, ok := toolJSON(t, s, "weather")["outputSchema"]; !ok {
		t.Error("a struct output must have an outputSchema")
	}
}

func TestAddToolReplacesSameName(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "first", weather)
	AddTool(s, "weather", "second", weather)
	res := listTools(t, s, "")
	if len(res.Tools) != 1 || res.Tools[0].Description != "second" {
		t.Errorf("tools = %+v, want one tool with the second description", res.Tools)
	}
}

func TestRawToolSchemaBytesUnchanged(t *testing.T) {
	const schema = `{"type":"object","required":["b","a"],"properties":{"b":{"type":"number","minimum":1.0},"a":{"type":"string"}}}`
	s := NewServer(Info{Name: "t", Version: "1"})
	var got json.RawMessage
	AddRawTool(s, protocol.Tool{Name: "raw", Description: "raw schema", InputSchema: json.RawMessage(schema)},
		func(_ context.Context, _ *Request, args json.RawMessage) (*protocol.CallToolResult, error) {
			got = args
			return &protocol.CallToolResult{Content: protocol.ContentList{protocol.TextContent{Text: "ok"}}}, nil
		})

	if !bytes.Contains(listToolsRaw(t, s), []byte(`"inputSchema":`+schema)) {
		t.Errorf("schema was re-encoded: %s", listToolsRaw(t, s))
	}
	res, _, code := callTool(t, s, "raw", `{"a":5}`)
	if code != 0 || res.IsError {
		t.Fatalf("raw tool should not validate arguments, code %d", code)
	}
	if string(got) != `{"a":5}` {
		t.Errorf("arguments reached the tool as %s", got)
	}
}

func TestHeaderParam(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", weather, WithHeaderParam("city", "X-City"))

	var schema struct {
		Properties map[string]map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(toolJSON(t, s, "weather")["inputSchema"], &schema); err != nil {
		t.Fatal(err)
	}
	var header string
	if err := json.Unmarshal(schema.Properties["city"]["x-mcp-header"], &header); err != nil || header != "X-City" {
		t.Errorf("x-mcp-header = %s, want X-City", schema.Properties["city"]["x-mcp-header"])
	}
	if got := s.HeaderParams("weather"); len(got) != 1 || got["city"] != "X-City" {
		t.Errorf("HeaderParams = %v, want city to X-City", got)
	}
	if got := s.HeaderParams("missing"); got != nil {
		t.Errorf("HeaderParams for an unknown tool = %v, want nil", got)
	}
}

func TestAddToolPanics(t *testing.T) {
	cases := []struct {
		name string
		fn   func(s *Server)
	}{
		{"non-object input", func(s *Server) {
			AddTool(s, "x", "", func(context.Context, *Request, string) (weatherOut, error) { return weatherOut{}, nil })
		}},
		{"non-object output", func(s *Server) {
			AddTool(s, "x", "", func(context.Context, *Request, weatherArgs) (string, error) { return "", nil })
		}},
		{"empty name", func(s *Server) { AddTool(s, "", "", weather) }},
		{"header for unknown property", func(s *Server) { AddTool(s, "x", "", weather, WithHeaderParam("nope", "X-Nope")) }},
		{"raw tool with empty name", func(s *Server) {
			AddRawTool(s, protocol.Tool{}, func(context.Context, *Request, json.RawMessage) (*protocol.CallToolResult, error) {
				return nil, nil
			})
		}},
		{"raw tool with invalid JSON schema", func(s *Server) {
			AddRawTool(s, protocol.Tool{Name: "x", InputSchema: json.RawMessage(`{"type":`)}, noopRaw)
		}},
		{"raw tool with non-object schema", func(s *Server) {
			AddRawTool(s, protocol.Tool{Name: "x", InputSchema: json.RawMessage(`{"type":"string"}`)}, noopRaw)
		}},
		{"raw tool with nil function", func(s *Server) {
			AddRawTool(s, protocol.Tool{Name: "x"}, nil)
		}},
		{"typed tool with non-object output via pointer to string", func(s *Server) {
			AddTool(s, "x", "", func(context.Context, *Request, weatherArgs) (*string, error) { return nil, nil })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			tc.fn(NewServer(Info{Name: "t", Version: "1"}))
		})
	}
}

func noopRaw(context.Context, *Request, json.RawMessage) (*protocol.CallToolResult, error) {
	return nil, nil
}

func TestAddToolPointerOutput(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "find", "", func(_ context.Context, _ *Request, in weatherArgs) (*weatherOut, error) {
		if in.City == "none" {
			return nil, nil
		}
		return &weatherOut{City: in.City}, nil
	})

	res, _, code := callTool(t, s, "find", `{"city":"Bangkok"}`)
	if code != 0 || res.IsError || string(res.StructuredContent) != `{"city":"Bangkok","tempC":0}` {
		t.Errorf("found: code %d, structured %s", code, res.StructuredContent)
	}
	_, _, code = callTool(t, s, "find", `{"city":"none"}`)
	if code != jsonrpc.CodeInternalError {
		t.Errorf("nil pointer output: code %d, want internal error", code)
	}
}

func TestAddToolMapInput(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "keys", "", func(_ context.Context, _ *Request, in map[string]any) (weatherOut, error) {
		return weatherOut{City: fmt.Sprint(len(in))}, nil
	})

	res, _, code := callTool(t, s, "keys", `{"a":1,"b":"x"}`)
	if code != 0 || res.IsError {
		t.Fatalf("map input: code %d, isError %v", code, res != nil && res.IsError)
	}
	if got := string(res.StructuredContent); got != `{"city":"2","tempC":0}` {
		t.Errorf("structuredContent = %s", got)
	}
}

func TestCallToolResultNotMutated(t *testing.T) {
	shared := &protocol.CallToolResult{Content: protocol.ContentList{protocol.TextContent{Text: "shared"}}}
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "shared", "", func(_ context.Context, _ *Request, _ weatherArgs) (*protocol.CallToolResult, error) {
		return shared, nil
	})

	for range 2 {
		if _, _, code := callTool(t, s, "shared", `{"city":"x"}`); code != 0 {
			t.Fatalf("code %d", code)
		}
	}
	if shared.ResultType != "" || shared.Meta != nil {
		t.Errorf("handler's result was written to: resultType %q, meta %v", shared.ResultType, shared.Meta)
	}
}

func TestRawToolError(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddRawTool(s, protocol.Tool{Name: "raw"}, func(context.Context, *Request, json.RawMessage) (*protocol.CallToolResult, error) {
		return nil, errors.New("upstream down")
	})
	res, _, code := callTool(t, s, "raw", "")
	if code != 0 || !res.IsError || textOf(t, res) != "upstream down" {
		t.Errorf("raw error: code %d, result %+v", code, res)
	}
}

func BenchmarkToolsCall(b *testing.B) {
	s := NewServer(Info{Name: "t", Version: "1"})
	AddTool(s, "weather", "", weather)
	msg := &jsonrpc.Message{
		ID:     idOf(1),
		Method: protocol.MethodToolsCall,
		Params: json.RawMessage(`{"_meta":` + testMeta + `,"name":"weather","arguments":{"city":"Bangkok"}}`),
	}
	if resp := HandleMessage(context.Background(), s, msg, nil, nil); resp == nil || resp.Error != nil {
		b.Fatalf("tools/call failed: %+v", resp)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		HandleMessage(context.Background(), s, msg, nil, nil)
	}
}
