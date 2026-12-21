# panda-mcp

MCP server that lets Claude and ChatGPT read PANDA data as the signed-in user.
Jira epic: [BSD-17](https://eli-eric.atlassian.net/browse/BSD-17).

> **Status: work in progress.** All tools of the first toolsets are in. No
> Entra sign-in yet
> ([BSD-19](https://eli-eric.atlassian.net/browse/BSD-19)); for development
> there is a [local-only dev sign-in](#local-dev-sign-in). Run it only locally
> until Entra sign-in lands.

## Tools

All tools are read-only and call the PANDA API as the signed-in user.

| Toolset | Tool | What it does | PANDA role |
| --- | --- | --- | --- |
| `search` | `search` | Systems and catalogue items matching one query, up to 20, with ids for `fetch` | any role of the systems or catalogue tools |
| | `fetch` | The full record behind an id from `search`, as text with a link to cite | same |
| `systems` | `systems_search` | Find systems by text, code, zone, location, type, level or parent; paged | `systems-view` |
| | `system_get` | One system by UID or EUN: details, path from the top, installed item, counts | `systems-view` |
| | `system_children` | Direct subsystems, up to 100 | `systems-view` |
| | `system_history` | Changes, newest first, optionally since a date; not who made them, and changes to people or notes without values | `systems-view` |
| | `system_relationships` | Linked systems by name, incoming and outgoing, up to 100 | `systems-view` |
| | `system_spare_parts` | Spare parts, what the system is a spare for (up to 100 each), coverage | `systems-view` |
| `catalogue` | `catalogue_items_search` | Find catalogue items by text (name, description, catalogue number, supplier), category with subcategories, or supplier; paged | `catalogue-view`, `catalogue-edit` or `catalogue-category-edit` |
| | `catalogue_item_get` | One item: category, supplier, manufacturer link, technical properties | same |
| | `catalogue_item_statistics` | How many pieces exist per facility: in systems, spare, in stock, … | `catalogue-view` |
| | `catalogue_categories` | Categories with their full path and UID, optional search | `catalogue-view`, `catalogue-edit` or `catalogue-category-edit` |
| `locations` | `zones_list` | Zones with code, parent zone and the system tree they belong to; search; paged | `zones-view` |
| | `room_card_get` | A room's status, operational state and purity class, by location code | `room-cards-view` |
| `codebooks` | `codebook_values` | Values of an allowed codebook (system types, zones, locations with building and floor, …) with UIDs for filters | a view or edit role of systems, catalogue, orders or publications |

Tools return whitelisted fields only. Prices, currencies, order numbers,
item notes, images, the people responsible for a system and who changed a
record are never decoded, let alone passed on.
`codebook_values` reads only the codebooks in `PANDA_MCP_CODEBOOKS`; the
codebooks of people (`EMPLOYEE`, `USER`, `PROCUREMENTER`) can't be enabled.

Each tool except `search` and `fetch` answers with a one-line summary, which
says when a list was cut off and how to get the rest, followed by the
result as JSON.

`search` and `fetch` have the shape ChatGPT expects from connectors and
company knowledge: one string argument each, results as `structuredContent`
plus the same JSON as text. Ids look like `system:<uid>` and
`catalogue-item:<uid>`. They cover a kind of record only while the caller may
see its own tools (`systems_search` and `system_get`, or
`catalogue_items_search` and `catalogue_item_get`), so the switches below
apply to them too, and `fetch` shows exactly what `system_get` and
`catalogue_item_get` show. They don't use PANDA's `/v1/global-search`, which
also returns orders and systems of other facilities.

A client profile therefore has to include the toolsets `search` should look
in: `PANDA_MCP_PROFILE_CHATGPT=search` alone keeps systems and catalogue data
from ChatGPT, and its `search` answers that it has nothing to look in. Use
e.g. `search,systems,catalogue`.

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

## Local dev sign-in

Until Entra sign-in works, a developer can sign in as themselves to build and
try tools ([BSD-32](https://eli-eric.atlassian.net/browse/BSD-32)). Every
request then acts as that PANDA user, with that user's roles.

1. Get your PANDA access token **from the same environment as
   `PANDA_API_URL`** (each environment signs tokens with its own secret):
   - signed in to the PANDA web app: open `/api/auth/session` on it in the same
     browser and copy `user.apiAccessToken`, or
   - with a PANDA username and password:
     `curl -s -X POST http://localhost:50000/v1/authenticate -H 'Content-Type: application/json' -d '{"username":"…","password":"…"}'`
     and copy `accessToken`.
2. Put it in `mcp/.env` (git-ignored) as `PANDA_MCP_DEV_TOKEN=…`. It is as
   good as your password: never commit or share it.
3. `make run`. The log shows a `DEV SIGN-IN ACTIVE` warning with your user
   and roles.
4. Connect to `http://127.0.0.1:50010/mcp`, e.g.
   `npx @modelcontextprotocol/inspector --cli http://127.0.0.1:50010/mcp --transport http --method tools/list`.

Safety rules, enforced by the service:

- At start-up the PANDA API checks the token (`GET /v1/getuser`); a rejected
  token stops the service. Roles come from the API, not from reading the token.
- `PANDA_MCP_PUBLIC_URL` must be a localhost address, or the service won't start.
- The service listens on 127.0.0.1 only and answers requests from other
  addresses with 403. In a container that makes it unreachable, so it can't be
  exposed by mistake.

Set `PANDA_MCP_DEV_CLIENT=chatgpt` to try a client profile locally.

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
| `PANDA_WEB_URL` | none | PANDA web app, e.g. `https://panda.eli-laser.eu`. Results link to their page there; without it they carry no links. |
| `PANDA_MCP_TOOLSETS` | `search,systems,catalogue,locations,codebooks` | Enabled toolsets. Known names: those plus `orders`, `publications`. Set but empty means no tools. |
| `PANDA_MCP_CODEBOOKS` | system, catalogue, location, zone and team codebooks | Codebooks `codebook_values` may read, e.g. `SYSTEM_TYPE,ZONE,LOCATION`. Set but empty means none. `EMPLOYEE`, `USER` and `PROCUREMENTER` are refused. |
| `PANDA_MCP_PROFILE_<CLIENT>` | none | Narrows the toolsets for one AI client, e.g. `PANDA_MCP_PROFILE_CHATGPT=search,systems`. Set but empty gives that client no tools. |
| `PANDA_MCP_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `PANDA_MCP_DEV_TOKEN` | none | Your PANDA access token for the [local dev sign-in](#local-dev-sign-in). Local use only. |
| `PANDA_MCP_DEV_CLIENT` | `dev` | Client name used with the dev sign-in, e.g. `chatgpt` to try that profile. |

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

Tools that cover other toolsets' data (`search`, `fetch`) check the same
switches per kind of record: `toolset.Visible(ctx, "system_get")` tells a
handler whether the caller may see that tool.

A tool the caller may not see isn't listed, and calling it fails like calling
an unknown tool. Requests without a signed-in user see no tools; until Entra
sign-in lands (BSD-19), that means every request unless the local dev sign-in
is on.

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
| `internal/tools` | The tool catalog (BSD-26 to BSD-29) |
| `internal/identity` | The signed-in user carried through a request |
| `internal/auth` | Sign-in: the local dev sign-in now, Entra ID with BSD-19 |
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
