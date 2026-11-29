package mcp

import (
	"context"

	"github.com/raven-clown/mcp-go-next/protocol"
)

// handleDiscover answers server/discover from the request's snapshot. A capability is advertised
// only when the registry has something for it, except logging, which every server has.
func (s *Server) handleDiscover(_ context.Context, req *Request) (protocol.Result, error) {
	sn := req.reg
	caps := protocol.ServerCapabilities{Logging: &protocol.Object{}}
	if len(sn.tools.keys) > 0 {
		caps.Tools = &protocol.ListChangedCapability{ListChanged: true}
	}
	if len(sn.prompts.keys) > 0 {
		caps.Prompts = &protocol.ListChangedCapability{ListChanged: true}
	}
	if len(sn.resources.keys) > 0 || len(sn.templates.keys) > 0 {
		caps.Resources = &protocol.ResourcesCapability{Subscribe: true, ListChanged: true}
	}
	caps.Extensions = s.cfg.extensions
	return &protocol.DiscoverResult{
		SupportedVersions: []string{protocol.LatestVersion},
		Capabilities:      caps,
		Instructions:      s.cfg.instructions,
	}, nil
}
