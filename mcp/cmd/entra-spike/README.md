# entra-spike (BSD-24)

Throwaway server for [BSD-24](https://eli-eric.atlassian.net/browse/BSD-24):
can Claude and ChatGPT sign a user in to a PANDA MCP server with Entra ID?
It has one tool, `whoami`, which returns the claims of the validated access
token. It reads no PANDA data and holds no client secrets. The secrets go only
into the Claude and ChatGPT connector settings.

What we learn here goes into BSD-19 (sign-in in panda-mcp). Delete this
command when that is done.

## What it does

| Path | Purpose |
| --- | --- |
| `/mcp` | MCP (Streamable HTTP, stateless). Without a valid token: 401 with `WWW-Authenticate: Bearer resource_metadata="…", scope="<App ID URI>/panda.read"`. Valid token without `panda.read`: 403. |
| `/.well-known/oauth-protected-resource/mcp` | Protected resource metadata (RFC 9728). Also served at `/.well-known/oauth-protected-resource`. |
| `/.well-known/oauth-authorization-server`, `/.well-known/openid-configuration` | Only with `SPIKE_AS_METADATA=local`, see below. |
| `/healthz` | Liveness. |

Token checks: signature against the tenant's keys, expiry, issuer (v2
`https://login.microsoftonline.com/<tenant>/v2.0` or v1
`https://sts.windows.net/<tenant>/`), `tid`, `aud` (one of
`ENTRA_AUDIENCES`) and `scp` containing `panda.read`.

The log has one line per request: path, status, `Mcp-Protocol-Version`, user
agent, the JSON-RPC method and, on `initialize`, the client's name, version
and requested protocol version. Requests to paths the server doesn't serve
show up as 404s, which tells us what each client probes. Accepted tokens are
logged with token version, issuer, audience, client app ID and scopes, and
without names or e-mail addresses.

### `SPIKE_AS_METADATA`

- `entra` (default): the resource metadata names the tenant's v2 issuer, and
  clients read Entra's own OpenID configuration. Entra's configuration doesn't
  list `code_challenge_methods_supported`, and MCP 2025-11-25 says clients
  must refuse an authorization server without it. Some clients do, some don't.
- `local`: the resource metadata names this server, which serves RFC 8414
  metadata with `code_challenge_methods_supported: ["S256"]` and Entra's
  authorize and token endpoints. The client still sends the user to Entra and
  exchanges the code with Entra, so this server never sees a code or a secret.

## Run locally

```sh
cp cmd/entra-spike/example.env .env   # from mcp/, then fill in the IDs
go run ./cmd/entra-spike
go test ./cmd/entra-spike             # tests sign their own tokens, no Entra needed
```

Local runs only work with a tunnel to a public HTTPS URL, because Claude and
ChatGPT connect from their own servers.

## Deploy on panda.eli-laser.eu

One-off, needs sudo: certificate and nginx site, from `nginx-mcp-dev.conf`.
`mcp-dev.panda.eli-beams.eu` already resolves to the server (wildcard DNS).

```sh
# from mcp/ on a workstation
rsync -a --delete --exclude .env ./ panda@panda.eli-laser.eu:mcp-spike/src/

# on the server
cd ~/mcp-spike/src
docker build -f cmd/entra-spike/Dockerfile --build-arg VERSION=$(date +%F) -t panda-mcp-entra-spike .
cp cmd/entra-spike/example.env ~/mcp-spike/spike.env   # fill in the IDs
docker run -d --name panda-mcp-entra-spike --restart unless-stopped \
  -p 127.0.0.1:50011:50011 --env-file ~/mcp-spike/spike.env panda-mcp-entra-spike
docker logs -f panda-mcp-entra-spike
```

To change a setting, edit `spike.env`, then `docker rm -f panda-mcp-entra-spike`
and run it again.

Check from outside:

```sh
curl -si https://mcp-dev.panda.eli-beams.eu/mcp -X POST | grep -i www-authenticate
curl -s https://mcp-dev.panda.eli-beams.eu/.well-known/oauth-protected-resource/mcp
```

Remove it when the spike is done: `docker rm -f panda-mcp-entra-spike`,
`docker rmi panda-mcp-entra-spike`, `rm -r ~/mcp-spike`. Someone with sudo then
removes `/etc/nginx/conf.d/panda-mcp-dev.conf`, reloads nginx and runs
`certbot delete --cert-name mcp-dev.panda.eli-beams.eu`.

## Entra settings (BSD-23)

- Resource app "PANDA MCP (dev)": scope `panda.read` under Expose an API.
  `ENTRA_APP_ID_URI` is its Application ID URI. `ENTRA_AUDIENCES` lists its
  client ID and its Application ID URI, so v1 and v2 tokens both pass.
- The MCP URL, `https://mcp-dev.panda.eli-beams.eu/mcp`, must also be an
  Application ID URI of the resource app. Claude sends it as the RFC 8707
  `resource` parameter to the authorize and token endpoints. Entra answers
  AADSTS9010010 when no app has that URI. An https URI needs a verified
  domain in the tenant, or access token version 2.
- Claude and ChatGPT client apps: redirect URIs on the **Web** platform. A
  confidential client on the SPA platform fails at the token exchange
  (AADSTS9002327). Each has API permission `panda.read` on the resource app,
  with admin consent or user consent allowed.
  - Claude (web, Desktop and mobile apps): `https://claude.ai/api/mcp/auth_callback`.
    Claude Code uses a loopback redirect instead; this spike doesn't cover it.
  - ChatGPT: the callback URL its setup screen shows,
    `https://chatgpt.com/connector/oauth/<callback id>`. ChatGPT uses the
    fixed `https://chatgpt.com/connector_platform_oauth_redirect` only for
    authorization servers that return `iss` in the authorization response
    (RFC 9207), which Entra doesn't. So: create the connector first, then
    register its callback URL.
- Both client apps also need Microsoft Graph delegated permission
  `offline_access` with admin consent. Claude and ChatGPT ask for it, to get
  refresh tokens. Without admin consent, members get a consent prompt, or an
  "approval required" error if user consent is off.

## Claude in an organization (Team, Enterprise)

An Owner adds the connector once, under Organization settings → Connectors →
Add → Custom → Web:
- the URL;
- "Your own OAuth client" with the client ID and secret.

On Enterprise, a custom role with library management can also add it.
Members don't add custom connectors themselves. Each member clicks Connect
and signs in with their own Entra account, so each gets their own token. The
connector's sign-in settings can't be edited later: to change them, remove
it and add it again, and every member connects again.

Claude requires `code_challenge_methods_supported` in the authorization
server metadata, so it needs `SPIKE_AS_METADATA=local`. It asks for
`offline_access` (refresh tokens) when the metadata lists it, which the local
metadata does.

Auto-connect (members connected without signing in) is out of scope:
- Its identity-provider variant supports Okta today, not Entra.
- Its Claude-issued variant needs an authorization server that accepts the
  JWT bearer grant with Claude's assertions, which Entra doesn't.

See Anthropic's connector docs: building/authentication,
building/enterprise-managed-auth, custom/add-unlisted.

## Test plan

For each client (Claude, ChatGPT), add a custom connector with URL
`https://mcp-dev.panda.eli-beams.eu/mcp`, plus the client ID and secret of
its Entra app in the connector's OAuth settings. Sign in, then ask it to run
`whoami`.

1. `SPIKE_AS_METADATA=local`: Claude and ChatGPT both require
   `code_challenge_methods_supported`, which Entra's metadata lacks.
2. On the Microsoft sign-in page, copy the authorize URL from the address bar
   and note `scope`, `resource`, `redirect_uri`, `code_challenge_method` and
   `prompt`.
3. Entra errors worth knowing:
   - AADSTS9010010: the `resource` parameter (the MCP URL) isn't an
     Application ID URI of the app whose scope is requested. See Entra
     settings above. If it persists with both URIs on the app, set
     `ENTRA_APP_ID_URI` to the MCP URL, so scope and resource name the same
     URI.
   - AADSTS65001: consent missing.
   - AADSTS50105: the user isn't in the assignment group.
   - AADSTS50011: the redirect URI isn't registered. The error shows the one
     the client sent.
4. Record in BSD-24, for each client:
   - the protocol version;
   - client name and version;
   - discovery paths probed;
   - the authorize parameters;
   - whether a pre-registered client works without dynamic registration;
   - token version, `iss`, `aud`, `azp`/`appid`, `scp`, and which username
     claim is present;
   - whether refresh works: a token expires after about 60–90 minutes, so
     ask `whoami` again after that, and the log should show no new sign-in;
   - the Application ID URI that worked.
