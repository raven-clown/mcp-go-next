package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/raven-clown/mcp-go-next/jsonrpc"
	"github.com/raven-clown/mcp-go-next/protocol"
)

func TestListCacheHit(t *testing.T) {
	s := newToolsetServer(setSelector("x"))
	first := listToolsRaw(t, s)
	encoded := s.encodes.Load()
	if encoded == 0 {
		t.Fatal("first list encoded nothing")
	}
	second := listToolsRaw(t, s)
	if got := s.encodes.Load(); got != encoded {
		t.Errorf("second list encoded again: %d, want %d", got, encoded)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("cached list differs:\n%s\n%s", first, second)
	}
}

func TestListCacheInvalidatedOnRegister(t *testing.T) {
	s := newToolsetServer(setSelector("x"))
	listToolsRaw(t, s)
	before := s.encodes.Load()
	AddTool(s, "e", "", noop, InToolset("x"))
	if got := toolNames(listTools(t, s, "")); !slices.Equal(got, []string{"a", "b", "d", "e"}) {
		t.Errorf("visible after register = %v", got)
	}
	if s.encodes.Load() == before {
		t.Error("list after a registration did not re-encode")
	}
}

func TestFilterBypassesCache(t *testing.T) {
	s := newToolsetServer(WithToolFilter(func(context.Context, *Request, protocol.Tool) bool { return true }))
	first := listToolsRaw(t, s)
	n := s.encodes.Load()
	second := listToolsRaw(t, s)
	if s.encodes.Load() == n {
		t.Error("filtered list was served from the cache")
	}
	if !bytes.Equal(first, second) {
		t.Errorf("filtered lists differ:\n%s\n%s", first, second)
	}
}

// Selections that differ must not share a cache key, even when a name contains a separator.
func TestSelectionKeyNoCollision(t *testing.T) {
	cases := []*Request{
		{toolsets: []string{"default", "x,y"}},
		{toolsets: []string{"default", "x", "y"}},
		{toolsets: []string{"default", "x|ro"}},
		{toolsets: []string{"default", "x"}, readOnly: true},
		{toolsets: []string{"default", "x"}},
		{toolsets: []string{"default", "x:1:y"}},
		{toolsets: []string{"default", "x", "1:y"}},
	}
	seen := map[string]int{}
	for i, req := range cases {
		key := selectionKey(req, protocol.CachePrivate)
		if j, ok := seen[key]; ok {
			t.Errorf("selections %d and %d share key %q", j, i, key)
		}
		seen[key] = i
	}
}

func TestForgedCursorNotCached(t *testing.T) {
	s := newToolsetServer()
	listToolsRaw(t, s)
	before := cachedPages(s)
	forged := base64.RawURLEncoding.EncodeToString([]byte("zzz"))
	listTools(t, s, forged)
	if got := cachedPages(s); got != before {
		t.Errorf("cached pages = %d after a forged cursor, want %d", got, before)
	}
}

func TestCacheScopePrivate(t *testing.T) {
	cases := []struct {
		name      string
		principal bool
		opts      []ServerOption
		want      protocol.CacheScope
	}{
		{name: "public config, anonymous, no selector or filter", opts: []ServerOption{WithCache(0, protocol.CachePublic)}, want: protocol.CachePublic},
		{name: "principal", principal: true, opts: []ServerOption{WithCache(0, protocol.CachePublic)}, want: protocol.CachePrivate},
		{name: "selector", opts: []ServerOption{WithCache(0, protocol.CachePublic), setSelector("x")}, want: protocol.CachePrivate},
		{name: "filter", opts: []ServerOption{WithCache(0, protocol.CachePublic), WithToolFilter(func(context.Context, *Request, protocol.Tool) bool { return true })}, want: protocol.CachePrivate},
		{name: "default config", want: protocol.CachePrivate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(Info{Name: "t", Version: "1"}, tc.opts...)
			AddTool(s, "a", "", noop)
			if tc.principal {
				s.Use(func(next Handler) Handler {
					return HandlerFunc(func(ctx context.Context, req *Request) (protocol.Result, error) {
						req.SetPrincipal(Principal{Subject: "u", Issuer: "i"})
						return next.Handle(ctx, req)
					})
				})
			}
			var got struct {
				CacheScope protocol.CacheScope `json:"cacheScope"`
			}
			if err := json.Unmarshal(listToolsRaw(t, s), &got); err != nil {
				t.Fatal(err)
			}
			if got.CacheScope != tc.want {
				t.Errorf("cacheScope = %q, want %q", got.CacheScope, tc.want)
			}
		})
	}
}

// cachedPages counts the pages the current snapshot holds.
func cachedPages(s *Server) int {
	sn := s.reg.current()
	sn.lists.mu.Lock()
	defer sn.lists.mu.Unlock()
	n := 0
	for _, e := range sn.lists.entries {
		n += len(e.pages)
	}
	return n
}

func BenchmarkToolsList500(b *testing.B) {
	s := NewServer(Info{Name: "t", Version: "1"})
	for i := range 500 {
		AddTool(s, fmt.Sprintf("tool%03d", i), "", noop, InToolset(fmt.Sprintf("ts%02d", i%20)))
	}
	msg := &jsonrpc.Message{ID: idOf(1), Method: protocol.MethodToolsList, Params: json.RawMessage(`{"_meta":` + testMeta + `}`)}
	if resp := HandleMessage(context.Background(), s, msg, nil, nil); resp == nil || resp.Error != nil {
		b.Fatalf("tools/list failed: %+v", resp)
	}
	b.Run("cold", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			// A registration with no change still publishes a new snapshot, which starts with an empty cache.
			s.reg.mutate(func(*snapshot) {})
			HandleMessage(context.Background(), s, msg, nil, nil)
		}
	})
	b.Run("warm", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			HandleMessage(context.Background(), s, msg, nil, nil)
		}
	})
}
