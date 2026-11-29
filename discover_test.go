package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/raven-clown/mcp-go-next/protocol"
)

func discover(t *testing.T, s *Server) map[string]json.RawMessage {
	t.Helper()
	resp := HandleMessage(context.Background(), s, requestMessage(t, 1, protocol.MethodDiscover, `{}`), nil, nil)
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(resp.Result, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestDiscoverCapabilities(t *testing.T) {
	tests := []struct {
		name  string
		opts  []ServerOption
		setup func(*snapshot)
		want  string
	}{
		{"empty", nil, nil, `{"logging":{}}`},
		{"tool", nil, func(sn *snapshot) {
			sn.tools.items["t"] = toolEntry{tool: protocol.Tool{Name: "t"}}
		}, `{"logging":{},"tools":{}}`},
		{"prompt", nil, func(sn *snapshot) {
			sn.prompts.items["p"] = protocol.Prompt{Name: "p"}
		}, `{"logging":{},"prompts":{}}`},
		{"resource", nil, func(sn *snapshot) {
			sn.resources.items["file:///a"] = protocol.Resource{URI: "file:///a", Name: "a"}
		}, `{"logging":{},"resources":{}}`},
		{"template", nil, func(sn *snapshot) {
			sn.templates.items["file:///{x}"] = protocol.ResourceTemplate{URITemplate: "file:///{x}", Name: "x"}
		}, `{"logging":{},"resources":{}}`},
		{"extension", []ServerOption{WithExtension("x.example/tasks", map[string]any{"poll": true})}, nil,
			`{"logging":{},"extensions":{"x.example/tasks":{"poll":true}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewServer(Info{Name: "t", Version: "1"}, tt.opts...)
			if tt.setup != nil {
				s.update(tt.setup, changeTools)
			}
			fields := discover(t, s)
			assertJSON(t, tt.want, fields["capabilities"])
		})
	}
}

func TestDiscoverNotificationsNeedBroker(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"})
	s.update(func(sn *snapshot) {
		sn.tools.items["t"] = toolEntry{tool: protocol.Tool{Name: "t"}}
		sn.resources.items["file:///a"] = protocol.Resource{URI: "file:///a", Name: "a"}
	})
	s.notifies = true
	assertJSON(t, `{"logging":{},"tools":{"listChanged":true},"resources":{"subscribe":true,"listChanged":true}}`,
		discover(t, s)["capabilities"])
}

func TestDiscoverVersionsAndInstructions(t *testing.T) {
	s := NewServer(Info{Name: "t", Version: "1"}, WithInstructions("search before you fetch"))
	fields := discover(t, s)
	assertJSON(t, `["2026-07-28"]`, fields["supportedVersions"])
	var instructions string
	if err := json.Unmarshal(fields["instructions"], &instructions); err != nil || instructions != "search before you fetch" {
		t.Fatalf("instructions = %q, %v", instructions, err)
	}
}
