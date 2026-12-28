# 0002. API contract: Protobuf and Connect

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

The same operations are used by the web app, the CLI, node agents, plugins and third-party integrations. Hosting companies expect a REST/JSON API with good documentation; agents need efficient streaming. Hand-written clients for each consumer would drift.

## Decision

1. The API is defined in **Protocol Buffers** under `api/`, in versioned packages named `innkeeper.<area>.v1` (for example `innkeeper.system.v1`).
2. **buf** lints the contracts, checks for breaking changes against the main branch, and generates code.
3. Services are served with **Connect** (`connectrpc.com/connect`). One handler speaks the Connect protocol (JSON or binary over HTTP/1.1 and HTTP/2), gRPC and gRPC-Web, so browsers, `curl` and gRPC clients all work.
4. Generated code is committed:
   - Go: `gen/go/...` (protobuf types and Connect stubs);
   - TypeScript: `web/packages/api/src/gen/...` (Protobuf-ES types; clients use `@connectrpc/connect-web`).
5. A resource-style **REST/JSON** façade with an OpenAPI 3.1 document is added before the public API is promised (P3), by transcoding from `google.api.http` annotations, so there is still one contract. ([ADR-0057](0057-for-other-programs.md) has an option of our own in place of those annotations.)
6. Conventions:
   - Connect services are served under `/rpc/` on the web UI and API listener (for example `/rpc/innkeeper.system.v1.SystemService/GetVersion`), so they never collide with the web app's routes or the future REST façade under `/api/`;
   - errors use Connect error codes, with structured details for field validation;
   - list calls use `page_size` and an opaque `page_token`;
   - mutating calls accept an `Idempotency-Key` header;
   - timestamps are `google.protobuf.Timestamp`, money is an integer amount in minor units plus an ISO 4217 currency code, never a float.

## Consequences

- Clients for the web app, CLI and agent are generated and typed.
- Breaking changes are caught in CI.
- The contracts are Apache-2.0, so commercial plugins and integrations can use them freely.
- Contributors need `buf` only when changing `.proto` files.

## Alternatives considered

- **OpenAPI-first REST**: friendly for integrators, but weak for agent streaming and code generation is less consistent across languages.
- **Plain gRPC**: browsers need a proxy; JSON debugging is harder.
- **GraphQL**: flexible for the UI, but a poor fit for agents, caching and rate limiting.
