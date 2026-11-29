package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/raven-clown/mcp-go-next/jsonrpc"
	"github.com/raven-clown/mcp-go-next/protocol"
)

func noop(context.Context, *Request, weatherArgs) (weatherOut, error) {
	return weatherOut{}, nil
}

func setSelector(names ...string) ServerOption {
	return WithToolsetSelector(func(context.Context, *Request) []string { return names })
}

// newToolsetServer registers a in the default toolset, b in x, c in y, d in x and y, and ro in y
// with readOnlyHint set.
func newToolsetServer(opts ...ServerOption) *Server {
	s := NewServer(Info{Name: "t", Version: "1"}, opts...)
	yes := true
	AddTool(s, "a", "", noop)
	AddTool(s, "b", "", noop, InToolset("x"))
	AddTool(s, "c", "", noop, InToolset("y"))
	AddTool(s, "d", "", noop, InToolset("x", "y"))
	AddTool(s, "ro", "", noop, InToolset("y"), WithAnnotations(protocol.ToolAnnotations{ReadOnlyHint: &yes}))
	return s
}

// callRaw sends tools/call for name with no arguments and returns the whole response.
func callRaw(t *testing.T, s *Server, name string) []byte {
	t.Helper()
	nameJSON, err := json.Marshal(name)
	if err != nil {
		t.Fatal(err)
	}
	params := `{"_meta":` + testMeta + `,"name":` + string(nameJSON) + `}`
	msg := &jsonrpc.Message{ID: idOf(1), Method: protocol.MethodToolsCall, Params: json.RawMessage(params)}
	resp := HandleMessage(context.Background(), s, msg, nil, nil)
	if resp == nil {
		t.Fatal("no response")
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestToolsetSelection(t *testing.T) {
	cases := []struct {
		name     string
		selector []string
		useSel   bool
		want     []string
	}{
		{name: "no selector sees everything", want: []string{"a", "b", "c", "d", "ro"}},
		{name: "one toolset", useSel: true, selector: []string{"x"}, want: []string{"a", "b", "d"}},
		{name: "other toolset", useSel: true, selector: []string{"y"}, want: []string{"a", "c", "d", "ro"}},
		{name: "both toolsets", useSel: true, selector: []string{"x", "y"}, want: []string{"a", "b", "c", "d", "ro"}},
		{name: "empty selection keeps default", useSel: true, want: []string{"a"}},
		{name: "unknown toolset keeps default", useSel: true, selector: []string{"nope"}, want: []string{"a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts []ServerOption
			if tc.useSel {
				opts = append(opts, setSelector(tc.selector...))
			}
			got := toolNames(listTools(t, newToolsetServer(opts...), ""))
			if !slices.Equal(got, tc.want) {
				t.Errorf("visible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHiddenToolCall(t *testing.T) {
	s := newToolsetServer(setSelector("x"))
	hidden := callRaw(t, s, "c")

	// A server that never had c gives the same bytes for the same name.
	unknown := callRaw(t, NewServer(Info{Name: "t", Version: "1"}, setSelector("x")), "c")
	if !bytes.Equal(hidden, unknown) {
		t.Errorf("hidden call = %s\nunknown call = %s", hidden, unknown)
	}
	if res, _, code := callTool(t, s, "a", `{"city":"x"}`); code != 0 || res.IsError {
		t.Errorf("visible default tool should be callable, code %d", code)
	}
}

func TestReadOnlyFlag(t *testing.T) {
	cases := []struct {
		name     string
		selector []string
		want     []string
	}{
		{name: "read-only with a toolset", selector: []string{ReadOnlyToolsets, "y"}, want: []string{"ro"}},
		{name: "read-only alone hides default tools", selector: []string{ReadOnlyToolsets}, want: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := toolNames(listTools(t, newToolsetServer(setSelector(tc.selector...)), ""))
			if !slices.Equal(got, tc.want) {
				t.Errorf("visible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDefaultToolsetAlwaysVisible(t *testing.T) {
	s := newToolsetServer(setSelector())
	if got := toolNames(listTools(t, s, "")); !slices.Equal(got, []string{"a"}) {
		t.Errorf("visible = %v, want [a]", got)
	}
}

func TestDescribeToolsetDoesNotChangeVisibility(t *testing.T) {
	s := newToolsetServer(setSelector("x"))
	s.DescribeToolset("x", "Things that read.")
	if got := toolNames(listTools(t, s, "")); !slices.Equal(got, []string{"a", "b", "d"}) {
		t.Errorf("visible = %v, want [a b d]", got)
	}
}

func TestToolsetsOnRequest(t *testing.T) {
	var seen []string
	s := newToolsetServer(WithToolsetSelector(func(context.Context, *Request) []string {
		return []string{"y", "x", "y", "nope"}
	}))
	s.Use(func(next Handler) Handler {
		return HandlerFunc(func(ctx context.Context, req *Request) (protocol.Result, error) {
			res, err := next.Handle(ctx, req)
			seen = req.Toolsets()
			return res, err
		})
	})
	listTools(t, s, "")
	if want := []string{"default", "x", "y"}; !slices.Equal(seen, want) {
		t.Errorf("Toolsets() = %v, want %v", seen, want)
	}
}
