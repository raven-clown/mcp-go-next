package mcp

import (
	"context"
	"maps"

	"github.com/raven-clown/mcp-go-next/protocol"
)

// handleDiscover answers server/discover from the request's snapshot. A capability is advertised
// only when the registry has something for it, except logging, which every server has. The list
// change and subscription flags wait for the broker (Task 12).
func (s *Server) handleDiscover(_ context.Context, req *Request) (protocol.Result, error) {
	sn := req.reg
	caps := protocol.ServerCapabilities{Logging: &protocol.Object{}}
	if len(sn.tools.keys) > 0 {
		caps.Tools = &protocol.ListChangedCapability{ListChanged: s.notifies}
	}
	if len(sn.prompts.keys) > 0 {
		caps.Prompts = &protocol.ListChangedCapability{ListChanged: s.notifies}
	}
	if len(sn.resources.keys) > 0 || len(sn.templates.keys) > 0 {
		caps.Resources = &protocol.ResourcesCapability{Subscribe: s.notifies, ListChanged: s.notifies}
	}
	caps.Extensions = maps.Clone(s.cfg.extensions)
	return &protocol.DiscoverResult{
		SupportedVersions: []string{protocol.LatestVersion},
		Capabilities:      caps,
		Instructions:      s.cfg.instructions,
	}, nil
}
