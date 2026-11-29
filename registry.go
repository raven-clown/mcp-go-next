package mcp

import (
	"maps"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/raven-clown/mcp-go-next/protocol"
)

type changeKind int

const (
	changeTools changeKind = iota + 1
	changePrompts
	changeResources
)

// table holds one kind of registered item by key, with the keys in ascending order.
type table[V any] struct {
	items map[string]V
	keys  []string
}

func emptyTable[V any]() table[V] {
	return table[V]{items: map[string]V{}}
}

func (t *table[V]) clone() table[V] {
	items := make(map[string]V, len(t.items))
	maps.Copy(items, t.items)
	return table[V]{items: items}
}

func (t *table[V]) sortKeys() {
	t.keys = make([]string, 0, len(t.items))
	for k := range t.items {
		t.keys = append(t.keys, k)
	}
	sort.Strings(t.keys)
}

// snapshot is one published state of the registry. It is never changed after it is stored.
type snapshot struct {
	toolsets  []string
	lists     listCache
	tools     table[toolEntry]
	prompts   table[protocol.Prompt]
	resources table[protocol.Resource]
	templates table[protocol.ResourceTemplate]
}

func newSnapshot() *snapshot {
	return &snapshot{
		toolsets:  []string{DefaultToolset},
		tools:     emptyTable[toolEntry](),
		prompts:   emptyTable[protocol.Prompt](),
		resources: emptyTable[protocol.Resource](),
		templates: emptyTable[protocol.ResourceTemplate](),
	}
}

func (sn *snapshot) clone() *snapshot {
	return &snapshot{
		tools:     sn.tools.clone(),
		prompts:   sn.prompts.clone(),
		resources: sn.resources.clone(),
		templates: sn.templates.clone(),
	}
}

func (sn *snapshot) sortKeys() {
	sn.tools.sortKeys()
	sn.toolsets = toolsetNames(sn.tools.items)
	sn.prompts.sortKeys()
	sn.resources.sortKeys()
	sn.templates.sortKeys()
}

// registry keeps the tools, prompts, resources and templates. Changes go to a working copy, and the
// copy is published as an immutable snapshot the next time a request or a list reads the registry.
// Registering many items in a row therefore costs one copy and one sort, not one of each per item.
type registry struct {
	mu        sync.Mutex
	work      *snapshot
	dirty     atomic.Bool
	published atomic.Pointer[snapshot]
}

func (r *registry) init() {
	r.work = newSnapshot()
	r.published.Store(newSnapshot())
}

// mutate applies fn to the working copy. The copy is marked dirty even when fn panics, so a
// partial change is not silently left out of later snapshots.
func (r *registry) mutate(fn func(*snapshot)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.dirty.Store(true)
	fn(r.work)
}

// current returns the published snapshot, publishing pending changes first. Requests keep the
// snapshot they started with, so a change made meanwhile does not reach them.
func (r *registry) current() *snapshot {
	if r.dirty.Load() {
		r.mu.Lock()
		if r.dirty.Load() {
			next := r.work.clone()
			next.sortKeys()
			r.published.Store(next)
			r.dirty.Store(false)
		}
		r.mu.Unlock()
	}
	return r.published.Load()
}

// update applies fn to the registry. changed names the kinds fn touched, for onChange.
func (s *Server) update(fn func(*snapshot), changed ...changeKind) {
	s.reg.mutate(fn)
	if s.onChange != nil {
		for _, k := range changed {
			s.onChange(k)
		}
	}
}

func (s *Server) RemoveTool(name string) {
	s.update(func(sn *snapshot) { delete(sn.tools.items, name) }, changeTools)
}

func (s *Server) RemovePrompt(name string) {
	s.update(func(sn *snapshot) { delete(sn.prompts.items, name) }, changePrompts)
}

func (s *Server) RemoveResource(uri string) {
	s.update(func(sn *snapshot) { delete(sn.resources.items, uri) }, changeResources)
}

func (s *Server) RemoveResourceTemplate(uriTemplate string) {
	s.update(func(sn *snapshot) { delete(sn.templates.items, uriTemplate) }, changeResources)
}
