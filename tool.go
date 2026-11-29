package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/raven-clown/mcp-go-next/jsonschema"
	"github.com/raven-clown/mcp-go-next/protocol"
)

// ToolFunc is a typed tool. The arguments are validated, decoded into In, and passed to fn. Out is
// encoded as structuredContent and as one text block.
type ToolFunc[In, Out any] func(ctx context.Context, req *Request, in In) (Out, error)

// RawToolFunc is a tool that receives its arguments unparsed and unvalidated.
type RawToolFunc func(ctx context.Context, req *Request, args json.RawMessage) (*protocol.CallToolResult, error)

// toolEntry is one registered tool: its wire form, its header params, and the code a call runs.
type toolEntry struct {
	tool     protocol.Tool
	headers  map[string]string
	toolsets []string
	call     func(ctx context.Context, req *Request, args json.RawMessage) (protocol.Result, error)
}

type toolConfig struct {
	title       string
	annotations *protocol.ToolAnnotations
	icons       []protocol.Icon
	meta        map[string]any
	headers     map[string]string
	toolsets    []string
}

// InToolset puts a tool in the named toolsets. A tool that names none is in DefaultToolset.
func InToolset(names ...string) ToolOption {
	return func(c *toolConfig) { c.toolsets = append(c.toolsets, names...) }
}

// ToolOption sets a field of a typed tool that its schema does not supply.
type ToolOption func(*toolConfig)

// WithTitle sets the display name of a tool.
func WithTitle(t string) ToolOption { return func(c *toolConfig) { c.title = t } }

// WithAnnotations sets the hints a client may use, such as readOnlyHint.
func WithAnnotations(a protocol.ToolAnnotations) ToolOption {
	return func(c *toolConfig) { c.annotations = &a }
}

// WithIcons sets the icons a client may show next to the tool.
func WithIcons(icons ...protocol.Icon) ToolOption { return func(c *toolConfig) { c.icons = icons } }

// WithToolMeta sets one key of the tool's _meta. value is encoded as JSON when the tool is added.
func WithToolMeta(key string, value any) ToolOption {
	return func(c *toolConfig) {
		if c.meta == nil {
			c.meta = map[string]any{}
		}
		c.meta[key] = value
	}
}

// WithHeaderParam sets x-mcp-header on the argument arg, so the transport sends its value in the
// header named header. The argument must be a property of the input schema.
func WithHeaderParam(arg, header string) ToolOption {
	return func(c *toolConfig) {
		if c.headers == nil {
			c.headers = map[string]string{}
		}
		c.headers[arg] = header
	}
}

// AddTool registers a tool. The input schema is inferred from In and the output schema from Out.
// Arguments are validated against the input schema before fn runs. Out may be
// *protocol.CallToolResult, which is returned as is and has no output schema.
//
// It panics when name is empty, when In or Out does not infer to a JSON object schema, when the
// schema does not compile, or when WithHeaderParam names a property the schema does not have. A
// tool with the same name is replaced.
func AddTool[In, Out any](s *Server, name, description string, fn ToolFunc[In, Out], opts ...ToolOption) {
	if name == "" {
		panic("mcp: AddTool: empty tool name")
	}
	inRaw, err := jsonschema.For[In]()
	if err != nil {
		panic(fmt.Sprintf("mcp: AddTool(%q): input schema: %v", name, err))
	}
	if !isObjectSchema(inRaw) {
		panic(fmt.Sprintf("mcp: AddTool(%q): input must infer to an object schema", name))
	}
	var outRaw json.RawMessage
	if reflect.TypeFor[Out]() != reflect.TypeFor[*protocol.CallToolResult]() {
		outRaw, err = jsonschema.For[Out]()
		if err != nil {
			panic(fmt.Sprintf("mcp: AddTool(%q): output schema: %v", name, err))
		}
		if !isObjectSchema(outRaw) {
			panic(fmt.Sprintf("mcp: AddTool(%q): output must infer to an object schema", name))
		}
	}

	var cfg toolConfig
	for _, o := range opts {
		o(&cfg)
	}
	tool := protocol.Tool{
		Name:         name,
		Title:        cfg.title,
		Description:  description,
		Icons:        cfg.icons,
		OutputSchema: outRaw,
		Annotations:  cfg.annotations,
		Meta:         encodeMeta(name, cfg.meta),
	}
	tool.InputSchema = withHeaderParams(name, inRaw, cfg.headers)
	schema, err := s.cfg.validator.Compile(tool.InputSchema)
	if err != nil {
		panic(fmt.Sprintf("mcp: AddTool(%q): compile input schema: %v", name, err))
	}
	s.addTool(name, toolEntry{tool: tool, headers: cfg.headers, toolsets: cfg.toolsets, call: typedCall(fn, schema)})
}

// AddRawTool registers a tool whose schema the caller wrote. The schema is sent as given, with key
// order and number spelling kept, and the arguments reach fn unvalidated. It panics when tool.Name is
// empty or when a schema is set and is not a JSON object schema.
func AddRawTool(s *Server, tool protocol.Tool, fn RawToolFunc) {
	if tool.Name == "" {
		panic("mcp: AddRawTool: empty tool name")
	}
	if fn == nil {
		panic(fmt.Sprintf("mcp: AddRawTool(%q): nil function", tool.Name))
	}
	if len(tool.InputSchema) > 0 && !isObjectSchema(tool.InputSchema) {
		panic(fmt.Sprintf("mcp: AddRawTool(%q): input schema must be a JSON object schema", tool.Name))
	}
	if len(tool.OutputSchema) > 0 && !isObjectSchema(tool.OutputSchema) {
		panic(fmt.Sprintf("mcp: AddRawTool(%q): output schema must be a JSON object schema", tool.Name))
	}
	// The caller keeps its own values, so later changes to them cannot race with listing.
	tool.InputSchema = slices.Clone(tool.InputSchema)
	tool.OutputSchema = slices.Clone(tool.OutputSchema)
	tool.Icons = slices.Clone(tool.Icons)
	tool.Meta = maps.Clone(tool.Meta)
	s.addTool(tool.Name, toolEntry{tool: tool, call: rawCall(fn)})
}

// HeaderParams returns the header params of a tool: argument name to header name. It is nil when the
// tool has none or does not exist.
func (s *Server) HeaderParams(tool string) map[string]string {
	e, ok := s.reg.current().tools.items[tool]
	if !ok || len(e.headers) == 0 {
		return nil
	}
	return maps.Clone(e.headers)
}

func (s *Server) addTool(name string, e toolEntry) {
	if len(e.toolsets) == 0 {
		e.toolsets = []string{DefaultToolset}
	}
	s.update(func(sn *snapshot) { sn.tools.items[name] = e }, changeTools)
}

func (s *Server) handleToolsCall(ctx context.Context, req *Request) (protocol.Result, error) {
	var p protocol.CallToolParams
	if err := req.DecodeParams(&p); err != nil {
		return nil, err
	}
	e, ok := req.reg.tools.items[p.Name]
	// A tool the request cannot see gets the same error as a tool that does not exist.
	if !ok || !s.toolVisible(ctx, req, e) {
		return nil, ErrInvalidParams("unknown tool: " + p.Name)
	}
	args := p.Arguments
	if len(args) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage("{}")
	}
	return e.call(ctx, req, args)
}

func typedCall[In, Out any](fn ToolFunc[In, Out], schema jsonschema.Schema) func(context.Context, *Request, json.RawMessage) (protocol.Result, error) {
	return func(ctx context.Context, req *Request, args json.RawMessage) (protocol.Result, error) {
		if err := schema.Validate(args); err != nil {
			return toolError("invalid arguments: " + err.Error()), nil
		}
		var in In
		if err := json.Unmarshal(args, &in); err != nil {
			return toolError("invalid arguments: " + err.Error()), nil
		}
		out, err := fn(ctx, req, in)
		if err != nil {
			return finishCall(nil, err)
		}
		if r, ok := any(out).(*protocol.CallToolResult); ok {
			return finishCall(r, nil)
		}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, fmt.Errorf("mcp: encode tool output: %w", err)
		}
		// A nil pointer or map encodes as null, which is not a valid structured result.
		if string(b) == "null" {
			return nil, errors.New("mcp: tool returned a null output")
		}
		return &protocol.CallToolResult{
			Content:           protocol.ContentList{protocol.TextContent{Text: string(b)}},
			StructuredContent: b,
		}, nil
	}
}

func rawCall(fn RawToolFunc) func(context.Context, *Request, json.RawMessage) (protocol.Result, error) {
	return func(ctx context.Context, req *Request, args json.RawMessage) (protocol.Result, error) {
		res, err := fn(ctx, req, args)
		return finishCall(res, err)
	}
}

// finishCall turns the outcome of a tool into a result. A *Error is a protocol error. Any other error
// becomes an isError result, so the model can see what went wrong and try again.
func finishCall(res *protocol.CallToolResult, err error) (protocol.Result, error) {
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e != nil {
			return nil, e
		}
		return toolError(err.Error()), nil
	}
	// stamp writes resultType and _meta into the result, so a result the tool keeps, such as a
	// package-level value, is copied first. The copy is shallow: stamp replaces fields, not map contents.
	if res == nil {
		return &protocol.CallToolResult{}, nil
	}
	c := *res
	return &c, nil
}

func toolError(msg string) *protocol.CallToolResult {
	return &protocol.CallToolResult{
		IsError: true,
		Content: protocol.ContentList{protocol.TextContent{Text: msg}},
	}
}

// isObjectSchema reports whether raw names "object" as its type. A map infers to ["object","null"],
// so a type list counts when it contains "object".
func isObjectSchema(raw json.RawMessage) bool {
	var s struct {
		Type json.RawMessage `json:"type"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	var one string
	if json.Unmarshal(s.Type, &one) == nil {
		return one == "object"
	}
	var many []string
	if json.Unmarshal(s.Type, &many) == nil {
		return slices.Contains(many, "object")
	}
	return false
}

// withHeaderParams adds x-mcp-header to the properties named in headers. The schema is decoded with
// numbers kept as text, so its numbers keep their spelling.
func withHeaderParams(name string, raw json.RawMessage, headers map[string]string) json.RawMessage {
	if len(headers) == 0 {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		panic(fmt.Sprintf("mcp: AddTool(%q): input schema: %v", name, err))
	}
	props, _ := doc["properties"].(map[string]any)
	for _, arg := range slices.Sorted(maps.Keys(headers)) {
		prop, ok := props[arg].(map[string]any)
		if !ok {
			panic(fmt.Sprintf("mcp: AddTool(%q): header param %q is not a property of the input schema", name, arg))
		}
		prop["x-mcp-header"] = headers[arg]
	}
	out, err := json.Marshal(doc)
	if err != nil {
		panic(fmt.Sprintf("mcp: AddTool(%q): input schema: %v", name, err))
	}
	return out
}

func encodeMeta(name string, meta map[string]any) protocol.Object {
	if len(meta) == 0 {
		return nil
	}
	out := make(protocol.Object, len(meta))
	for k, v := range meta {
		b, err := json.Marshal(v)
		if err != nil {
			panic(fmt.Sprintf("mcp: AddTool(%q): _meta %q: %v", name, k, err))
		}
		out[k] = b
	}
	return out
}
