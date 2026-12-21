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
- Claude and ChatGPT client apps: redirect URIs on the **Web** platform. A
  confidential client on the SPA platform fails at the token exchange
  (AADSTS9002327). Each has API permission `panda.read` on the resource app,
  with admin consent or user consent allowed.
  - Claude: `https://claude.ai/api/mcp/auth_callback`. Check Anthropic's
    custom connector docs for the current list; it may include
    `https://claude.com/api/mcp/auth_callback`.
  - ChatGPT: `https://chatgpt.com/connector_platform_oauth_redirect`.

## Test plan

For each client (Claude, ChatGPT), add a custom connector with URL
`https://mcp-dev.panda.eli-beams.eu/mcp`, plus the client ID and secret of
its Entra app in the connector's OAuth settings. Sign in, then ask it to run
`whoami`.

1. `SPIKE_AS_METADATA=entra`. If the client refuses before the Microsoft
   sign-in page appears, look at the log for which paths it probed and switch
   to `local`.
2. On the Microsoft sign-in page, copy the authorize URL from the address bar
   and note `scope`, `resource`, `redirect_uri`, `code_challenge_method` and
   `prompt`.
3. Entra errors worth knowing:
   - AADSTS9010010: the `resource` parameter (the MCP URL) doesn't match the
     requested scope's app. Try an Application ID URI equal to the MCP URL,
     `https://mcp-dev.panda.eli-beams.eu/mcp`. That needs `eli-beams.eu` to
     be a verified domain in the tenant.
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
     ask `whoami` again after that;
   - the Application ID URI that worked.
