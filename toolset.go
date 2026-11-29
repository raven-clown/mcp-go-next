package mcp

import (
	"context"
	"slices"

	"github.com/raven-clown/mcp-go-next/protocol"
)

const (
	// DefaultToolset holds the tools that name no toolset, and it is always visible.
	DefaultToolset = "default"
	// ReadOnlyToolsets is not a toolset. A selector returns it to show only tools with readOnlyHint set.
	ReadOnlyToolsets = "read-only"
)

// WithToolsetSelector chooses the toolsets a request sees. It runs after middleware, so it can read
// the principal. Without a selector every toolset is visible.
func WithToolsetSelector(fn func(ctx context.Context, req *Request) []string) ServerOption {
	return func(c *serverConfig) { c.selector = fn }
}

// WithToolFilter hides each tool for which fn returns false, on tools/list and on tools/call. Lists
// built with a filter are encoded per request and are not cached.
func WithToolFilter(fn func(ctx context.Context, req *Request, t protocol.Tool) bool) ServerOption {
	return func(c *serverConfig) { c.filter = fn }
}

// DescribeToolset records a description for a toolset. It does not change what is visible. The
// protocol has no field to send it in yet.
func (s *Server) DescribeToolset(name, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.toolsetDesc == nil {
		s.toolsetDesc = map[string]string{}
	}
	s.toolsetDesc[name] = description
}

// resolveToolsets sets the toolsets and the read-only flag of req. Without a selector the request
// gets every toolset, which the snapshot already holds, so nothing is copied.
func (s *Server) resolveToolsets(ctx context.Context, req *Request) {
	if s.cfg.selector == nil {
		req.toolsets = req.reg.toolsets
		return
	}
	names := []string{DefaultToolset}
	req.readOnly = false
	for _, n := range s.cfg.selector(ctx, req) {
		if n == ReadOnlyToolsets {
			req.readOnly = true
			continue
		}
		// A name no tool has changes nothing visible, so it is not kept. Keeping it would only let
		// a selector fill the cache with keys.
		if slices.Contains(req.reg.toolsets, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	req.toolsets = slices.Compact(names)
}

// toolVisible reports whether req may see tool e in a list and call it.
func (s *Server) toolVisible(ctx context.Context, req *Request, e toolEntry) bool {
	if !inToolsets(e.toolsets, req.toolsets) {
		return false
	}
	if req.readOnly && !readOnlyHint(e.tool) {
		return false
	}
	return s.cfg.filter == nil || s.cfg.filter(ctx, req, e.tool)
}

// inToolsets reports whether a tool in the own toolsets is in the selected ones. A tool with no
// toolset is in the default toolset.
func inToolsets(own, selected []string) bool {
	if len(own) == 0 {
		return slices.Contains(selected, DefaultToolset)
	}
	for _, n := range own {
		if slices.Contains(selected, n) {
			return true
		}
	}
	return false
}

func readOnlyHint(t protocol.Tool) bool {
	return t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
}

// toolsetNames returns the default toolset and every toolset a tool names, sorted.
func toolsetNames(items map[string]toolEntry) []string {
	names := []string{DefaultToolset}
	for _, e := range items {
		names = append(names, e.toolsets...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// cacheScopeFor is the cache scope a list gets when its handler sets none. A request that has a
// principal, or sees a selection or a filter, may get a different answer from another request, so
// its result is private.
func (s *Server) cacheScopeFor(req *Request) protocol.CacheScope {
	if req.principal != nil || s.cfg.selector != nil || s.cfg.filter != nil {
		return protocol.CachePrivate
	}
	return s.cfg.cacheScope
}
