package mcp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/raven-clown/mcp-go-next/protocol"
)

// listCacheLimit caps the selections one snapshot keeps. A selection past the cap is listed per request.
const listCacheLimit = 32

// listCache holds the encoded tools/list pages of one snapshot. A snapshot never changes, so a
// registration, which publishes a new snapshot, starts with an empty cache.
type listCache struct {
	mu      sync.Mutex
	entries map[string]*listEntry
}

// listEntry is the set of tools one selection can see, with the pages encoded so far.
type listEntry struct {
	keys  []string
	pages map[string]listPage
	// nexts holds the cursors that stored pages hand out. Any other cursor, such as one a client
	// made up, is encoded and not kept, so forged cursors cannot grow the cache.
	nexts map[string]bool
}

// listPage is one encoded page of tools/list: the tools array and the cursor for the next page.
type listPage struct {
	tools []byte
	next  string
}

// toolsListResult is a tools/list result whose tools are already encoded.
type toolsListResult struct {
	protocol.ResultBase
	protocol.CacheFields
	tools []byte
	next  string
}

func (r *toolsListResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Meta       protocol.Object     `json:"_meta,omitempty"`
		ResultType protocol.ResultType `json:"resultType"`
		TTLMs      int64               `json:"ttlMs"`
		CacheScope protocol.CacheScope `json:"cacheScope"`
		Tools      json.RawMessage     `json:"tools"`
		NextCursor string              `json:"nextCursor,omitempty"`
	}{r.Meta, r.ResultType, r.TTLMs, r.CacheScope, r.tools, r.next})
}

// toolsPage returns the page of the tools req may see that cursor names. Without a filter the
// pages are cached per selection.
//
// The lock covers only the map and the stored pages. The filter and the encoding run outside it, so
// one slow filter does not hold up other lists. Two requests may encode the same page at once; both
// results are the same, and the second store is harmless.
func (s *Server) toolsPage(ctx context.Context, req *Request, cursor string) (listPage, error) {
	c := &req.reg.lists
	cacheable := s.cfg.filter == nil

	var key string
	var e *listEntry
	if cacheable {
		key = selectionKey(req)
		c.mu.Lock()
		e = c.entries[key]
		c.mu.Unlock()
	}
	if e == nil {
		e = &listEntry{keys: s.visibleKeys(ctx, req), pages: map[string]listPage{}, nexts: map[string]bool{}}
		if cacheable {
			c.mu.Lock()
			if existing, ok := c.entries[key]; ok {
				e = existing
			} else if len(c.entries) < listCacheLimit {
				if c.entries == nil {
					c.entries = map[string]*listEntry{}
				}
				c.entries[key] = e
			}
			c.mu.Unlock()
		}
	}

	c.mu.Lock()
	pg, hit := e.pages[cursor]
	c.mu.Unlock()
	if hit {
		return pg, nil
	}

	view := table[toolEntry]{items: req.reg.tools.items, keys: e.keys}
	entries, next, err := page(&view, cursor, s.pageSize())
	if err != nil {
		return listPage{}, err
	}
	tools, err := s.encodeTools(entries)
	if err != nil {
		return listPage{}, err
	}
	pg = listPage{tools: tools, next: next}
	if cacheable {
		c.mu.Lock()
		if cursor == "" || e.nexts[cursor] {
			e.pages[cursor] = pg
			if next != "" {
				e.nexts[next] = true
			}
		}
		c.mu.Unlock()
	}
	return pg, nil
}

// visibleKeys returns the keys of the tools req may see, in order.
func (s *Server) visibleKeys(ctx context.Context, req *Request) []string {
	keys := make([]string, 0, len(req.reg.tools.keys))
	for _, k := range req.reg.tools.keys {
		if s.toolVisible(ctx, req, req.reg.tools.items[k]) {
			keys = append(keys, k)
		}
	}
	return keys
}

// selectionKey names what req may see: its toolsets, its read-only flag and its cache scope, since
// the scope is part of the bytes.
// Each name is written with its length, so a name that holds a separator cannot make two selections
// share a key, and the count says where the names end.
func selectionKey(req *Request) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(req.toolsets)))
	for _, n := range req.toolsets {
		b.WriteString(":")
		b.WriteString(strconv.Itoa(len(n)))
		b.WriteString(":")
		b.WriteString(n)
	}
	if req.readOnly {
		b.WriteString("|ro")
	} else {
		b.WriteString("|rw")
	}
	return b.String()
}

// encodeTools encodes a page of tools as a JSON array, an empty page as []. Each call is counted, so
// tests can tell a cache hit from a re-encode.
func (s *Server) encodeTools(entries []toolEntry) ([]byte, error) {
	s.encodes.Add(1)
	tools := make(protocol.List[protocol.Tool], len(entries))
	for i, e := range entries {
		tools[i] = e.tool
	}
	return json.Marshal(tools)
}
