# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Versions are `v0.<phase>.<n>`: every release in phase 1 of the roadmap is `v0.1.x`.

Each line ends with the pull requests that made the change, such as `(#12)` or `(#12, #15)`. The release notes link them and credit their authors. A pre-release tag such as `v0.2.0-rc.1` needs its own section, `## [0.2.0-rc.1]`.

## [Unreleased]

## [0.1.6] - 2026-11-29

### Added

- Toolsets. `InToolset` puts a tool in named toolsets, and tools with none are in `DefaultToolset`, which is always visible. `WithToolsetSelector` chooses the toolsets for each request after middleware has run, and `WithToolFilter` hides tools by a function. A hidden tool gets the same error as a tool that does not exist. `tools/list` pages are cached per selection and reset on each registration, and a list is private when the request has a principal, a selector or a filter. (#89)

## [0.1.5] - 2026-11-29

### Added

- `AddTool` and `AddRawTool` register tools. `AddTool` infers the input and output schemas from Go types and validates arguments before the handler runs; `AddRawTool` sends a schema you wrote and passes arguments through unvalidated. `tools/call` returns an unknown tool as -32602, an `*Error` as a protocol error and any other error as an `isError` result. Options are `WithTitle`, `WithAnnotations`, `WithIcons`, `WithToolMeta` and `WithHeaderParam`. (#86)

## [0.1.4] - 2026-11-29

### Added

- `tools/list`, `resources/list`, `resources/templates/list` and `prompts/list` return pages in key order. A cursor stays valid when items are added or removed between pages, and an invalid cursor gets -32602. `server/discover` reports the capabilities the registry has, so logging is always present and the list-change flags wait for subscriptions. Registration is cheap: 5,000 tools registered one at a time take 0.8 ms in total, since the registry publishes once per read. The functions that add tools arrive with Task 8. (#84)

## [0.1.3] - 2026-11-22

### Added

- `Principal`, set by auth middleware with `req.SetPrincipal`, for knowing who is calling without sessions. (#79)
- `Handles[T]`, for state a client refers to by ID across requests, such as a cart or a query cursor. Each value belongs to the principal that created it, and any other principal gets `ErrHandleNotFound`, the same as for an unknown ID. Handles expire after a TTL, and the memory store keeps at most 10,000 by default, and 1,000 per owner so one principal cannot push out the others. A `HandleStore` such as Redis can replace the memory store for servers with several replicas. (#79)
- `WithObserver`, which sees every request's start and its outcome with the duration, for metrics without middleware. (#79)

## [0.1.2] - 2026-11-22

### Added

- `Server`, `Handler`, `Middleware`, `Request` and `Error`, plus `HandleMessage`, the entry point a transport calls for each message. It checks the protocol version, recovers panics into internal errors, keeps the text of unexpected errors from the client, and stamps `resultType`, server info and cache fields on every result. A small request round trip takes about 3.8 µs. There are no tools, resources or transports yet. (#77)

## [0.1.1] - 2026-11-22

### Changed

- `jsonrpc.Decode` reads the envelope in one pass and copies only the fields it keeps. A small `tools/call` decodes in under 1 µs with 10 allocations, about half the time it took before. A 1 MiB request now decodes as fast as mark3labs/mcp-go, where it was slower before. The numbers are in `docs/benchmarks.md`. (#75)

### Added

- `docs/benchmarks.md` compares mcp-go-next with mark3labs/mcp-go and the official go-sdk on the same inputs. It covers decoding, validating, compiling and inferring schemas, and lists where mcp-go-next does not win. The comparison code is in `bench/`, a separate module, and runs with `make bench-compare`. (#75)

## [0.1.0] - 2026-11-22

The first building blocks. There is no server or client yet: this release has the wire format, the protocol types and JSON Schema support that the server and client are built on.

### Added

- `jsonrpc` package: decodes and encodes JSON-RPC 2.0 messages, one per frame.
  - Request IDs keep the exact bytes the peer sent, so `1.0` and `9007199254740993` come back unchanged.
  - Batches, trailing data, keys in the wrong case and malformed error objects are refused, with the error code to send back.
  - `Encode` refuses any message that `Decode` would reject.
  - (#67, #70)
- `protocol` package: the base wire types of MCP 2026-07-28.
  - Capabilities, request `_meta`, results, cache fields and log levels.
  - Checked field by field against the official `schema.json`, which is vendored with all 131 official examples.
  - (#68)
- `protocol` feature types: tools, resources, prompts, completion, discovery, subscriptions, multi round-trip input requests, sampling, elicitation, roots and notifications.
  - Every official example round-trips. One example breaks the schema by leaving out `ttlMs` and `cacheScope`; the test notes it, and the types still follow the schema.
  - Required arrays are never written as `null`.
  - Tool blocks may only appear in sampling, so content cannot nest without limit.
  - Tokens and request IDs accept only strings and numbers.
  - (#69)
- `jsonschema` package, part 1: builds a JSON Schema from Go types.
  - It follows `encoding/json`: tags, omitempty, embedded structs and `,string`.
  - Pointers, slices and maps accept `null`, so what Go writes for ordinary types passes its own schema.
  - Recursive types use `$defs`.
  - `jsonschema` tags set descriptions, enums, bounds and patterns.
  - A type can supply its own schema with no reflection.
  - (#71)
- `jsonschema` package, part 2: a bounded validator for tool arguments.
  - Numbers are compared exactly.
  - Depth, steps, number length, error count and error size are all capped.
  - Only local `$ref` is allowed, so nothing is fetched from the network.
  - Typical tool arguments validate in about 3 µs.
  - (#71, #72)

[Unreleased]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.6...HEAD
[0.1.6]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/raven-clown/mcp-go-next/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/raven-clown/mcp-go-next/releases/tag/v0.1.0
