package mcp

import (
	"context"
	"encoding/base64"
	"sort"

	"github.com/raven-clown/mcp-go-next/protocol"
)

// page returns up to size items after cursor, in key order, and the cursor for the next page. The
// cursor is the last key of this page, base64url encoded, so an item added before it does not shift
// the pages after it.
func page[V any](tb *table[V], cursor string, size int) ([]V, string, error) {
	start := 0
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, "", ErrInvalidParams("invalid cursor")
		}
		after := string(raw)
		start = sort.Search(len(tb.keys), func(i int) bool { return tb.keys[i] > after })
	}
	n := min(size, len(tb.keys)-start)
	out := make([]V, 0, n)
	for _, k := range tb.keys[start : start+n] {
		out = append(out, tb.items[k])
	}
	next := ""
	if end := start + n; n > 0 && end < len(tb.keys) {
		next = base64.RawURLEncoding.EncodeToString([]byte(tb.keys[end-1]))
	}
	return out, next, nil
}

// Results share their values with the registry, so middleware must not change them.

func (s *Server) pageSize() int {
	if s.cfg.pageSize < 1 {
		return 100
	}
	return s.cfg.pageSize
}

func (s *Server) registerBuiltins() {
	s.handle(protocol.MethodDiscover, HandlerFunc(s.handleDiscover))
	s.handle(protocol.MethodToolsList, HandlerFunc(s.handleToolsList))
	s.handle(protocol.MethodToolsCall, HandlerFunc(s.handleToolsCall))
	s.handle(protocol.MethodResourcesList, HandlerFunc(s.handleResourcesList))
	s.handle(protocol.MethodResourceTemplatesList, HandlerFunc(s.handleResourceTemplatesList))
	s.handle(protocol.MethodPromptsList, HandlerFunc(s.handlePromptsList))
}

func (s *Server) handleToolsList(ctx context.Context, req *Request) (protocol.Result, error) {
	var p protocol.PaginatedParams
	if err := req.DecodeParams(&p); err != nil {
		return nil, err
	}
	pg, err := s.toolsPage(ctx, req, p.Cursor)
	if err != nil {
		return nil, err
	}
	// The handler sets the cache fields, so stamp leaves them alone and the cached page is reused.
	return &toolsListResult{
		CacheFields: protocol.CacheFields{TTLMs: s.cfg.cacheTTL.Milliseconds(), CacheScope: s.cacheScopeFor(req)},
		tools:       pg.tools,
		next:        pg.next,
	}, nil
}

func (s *Server) handleResourcesList(_ context.Context, req *Request) (protocol.Result, error) {
	var p protocol.PaginatedParams
	if err := req.DecodeParams(&p); err != nil {
		return nil, err
	}
	items, next, err := page(&req.reg.resources, p.Cursor, s.pageSize())
	if err != nil {
		return nil, err
	}
	return &protocol.ListResourcesResult{Resources: items, NextCursor: next}, nil
}

func (s *Server) handleResourceTemplatesList(_ context.Context, req *Request) (protocol.Result, error) {
	var p protocol.PaginatedParams
	if err := req.DecodeParams(&p); err != nil {
		return nil, err
	}
	items, next, err := page(&req.reg.templates, p.Cursor, s.pageSize())
	if err != nil {
		return nil, err
	}
	return &protocol.ListResourceTemplatesResult{ResourceTemplates: items, NextCursor: next}, nil
}

func (s *Server) handlePromptsList(_ context.Context, req *Request) (protocol.Result, error) {
	var p protocol.PaginatedParams
	if err := req.DecodeParams(&p); err != nil {
		return nil, err
	}
	items, next, err := page(&req.reg.prompts, p.Cursor, s.pageSize())
	if err != nil {
		return nil, err
	}
	return &protocol.ListPromptsResult{Prompts: items, NextCursor: next}, nil
}
