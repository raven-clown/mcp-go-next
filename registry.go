package mcp

import (
	"maps"
	"sort"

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
	tools     table[protocol.Tool]
	prompts   table[protocol.Prompt]
	resources table[protocol.Resource]
	templates table[protocol.ResourceTemplate]
}

func newSnapshot() *snapshot {
	return &snapshot{
		tools:     emptyTable[protocol.Tool](),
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
	sn.prompts.sortKeys()
	sn.resources.sortKeys()
	sn.templates.sortKeys()
}

// update applies fn to a copy of the registry and publishes the copy. Requests already running keep
// the snapshot they started with. changed names the kinds fn touched.
func (s *Server) update(fn func(*snapshot), changed ...changeKind) {
	s.regMu.Lock()
	next := s.registry.Load().clone()
	fn(next)
	next.sortKeys()
	s.registry.Store(next)
	s.regMu.Unlock()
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
