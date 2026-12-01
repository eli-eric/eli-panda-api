# panda-mcp

MCP server that lets Claude and ChatGPT read PANDA data as the signed-in user.
Jira epic: [BSD-17](https://eli-eric.atlassian.net/browse/BSD-17).

> **Status: skeleton ([BSD-25](https://eli-eric.atlassian.net/browse/BSD-25)).**
> No sign-in and no tools yet. Run it only locally until sign-in lands
> ([BSD-19](https://eli-eric.atlassian.net/browse/BSD-19)).

## How it fits

```
Claude / ChatGPT ──MCP over HTTPS──► panda-mcp ──REST, as the user──► PANDA API ──► Neo4j
```

panda-mcp is a separate service. It calls the PANDA REST API with the
signed-in user's token, so the API's existing role checks apply. It never
reads Neo4j directly and has no PANDA permissions of its own.

## Endpoints

| Path | Purpose |
| --- | --- |
| `/mcp` | MCP endpoint, Streamable HTTP, stateless. Speaks protocol 2026-07-28; clients on 2025-11-25 and older still work. Browser requests from another origin get 403; `GET` gets 405. |
| `/healthz` | Liveness: 200 while the process serves requests. |
| `/readyz` | Readiness: 200 when the PANDA API is reachable, 503 otherwise. |

## Run locally

```sh
cp example.env .env   # point PANDA_API_URL at a running API
make run
```

Or as part of the local Docker stack (API + Neo4j + panda-mcp), from the repo root:

```sh
docker compose -f docker-compose-local.yml up -d --build
```

## Configuration

All settings come from environment variables; a `.env` file is read for local
development. Invalid values stop the service at start-up, with every problem
listed at once.

| Variable | Default | Meaning |
| --- | --- | --- |
| `PANDA_API_URL` | required | PANDA REST API base URL, without `/v1`. |
| `PANDA_MCP_PORT` | `50010` | HTTP port. |
| `PANDA_MCP_PUBLIC_URL` | `http://localhost:<port>` | Address clients use to reach the service. Becomes the OAuth resource identifier with BSD-19. |
| `PANDA_MCP_API_TIMEOUT` | `10s` | Timeout for each call to the PANDA API. |
| `PANDA_MCP_TOOLSETS` | `search,systems,catalogue,locations,codebooks` | Enabled toolsets. Known names: those plus `orders`, `publications`. Set but empty means no tools. |
| `PANDA_MCP_PROFILE_<CLIENT>` | none | Narrows the toolsets for one AI client, e.g. `PANDA_MCP_PROFILE_CHATGPT=search,systems`. Set but empty gives that client no tools. |
| `PANDA_MCP_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |

Sign-in settings (Entra tenant, app IDs, the token-exchange secret) are added
with BSD-19.

## Which tools a caller sees

Three switches decide it ([BSD-18](https://eli-eric.atlassian.net/browse/BSD-18)):

1. **Toolsets on the server** (`PANDA_MCP_TOOLSETS`). Tools of a switched-off
   toolset are never registered.
2. **Client profile** (`PANDA_MCP_PROFILE_<CLIENT>`). Narrows the toolsets for
   one AI client. Clients without a profile get all enabled toolsets.
3. **The user's PANDA roles.** Each tool declares the roles that may use it;
   one is enough. The PANDA API still checks roles on every call.

A tool the caller may not see isn't listed, and calling it fails like calling
an unknown tool. Requests without a signed-in user see no tools; until sign-in
lands (BSD-19), that means every request.

Every tool must be marked read-only and declare at least one PANDA role. The
service refuses to start otherwise.

**Emergency stops**, fastest first: stop the service; disable the Entra
enterprise app (no new sign-ins; tokens already issued expire within about an
hour); switch a toolset or a client profile off and restart.

## Try it with MCP Inspector

```sh
npx @modelcontextprotocol/inspector --cli http://localhost:50010/mcp --transport http --method tools/list
```

Inspector 2.17 still negotiates protocol 2025-11-25, which is a handy check
that the fallback works.

## Development

This is its own Go module (`panda/mcp`, Go 1.25), separate from the API
module, so `go test ./...` in the repo root does not include it.

```sh
make test          # go test ./...
make vet           # go vet ./...
make build         # bin/panda-mcp
make docker-build  # panda-mcp:<git describe>
```

| Path | Contents |
| --- | --- |
| `main.go` | Start-up: configuration, logging, HTTP server, graceful shutdown |
| `internal/config` | Reads and validates the environment |
| `internal/server` | `/mcp`, health checks, access log, one MCP server per set of visible tools |
| `internal/toolset` | Toolset names, tool definitions, the policy deciding who sees which tool |
| `internal/tools` | The tool catalog (filled by BSD-26 to BSD-29) |
| `internal/identity` | The signed-in user carried through a request |
| `internal/pandaapi` | Client for the PANDA REST API |

### Adding a tool

Define it with `toolset.New` in `internal/tools` and add it to `Catalog`:

```go
toolset.New(toolset.Systems, []string{"systems-view"}, &mcp.Tool{
    Name:        "system_get",
    Description: "One system by UID: code, type, location, zone, attributes.",
    Annotations: toolset.ReadOnlyAnnotations("Get system"),
}, handler)
```

The access log records the MCP method and target from the standard
`Mcp-Method` and `Mcp-Name` headers. It must never record the
`Authorization` header or request bodies.
