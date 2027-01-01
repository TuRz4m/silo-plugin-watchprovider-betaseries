# Login relay

BetaSeries logins need the app's secret, which can't be in a public plugin. This small service keeps the secret on one server and makes the two login calls that need it. After the login, the plugin talks to BetaSeries directly.

The relay stores nothing. It never logs the secret, a login code or a token.

| Route | Purpose |
|---|---|
| `POST /v1/device` | Starts a login and returns the code to show |
| `POST /v1/token` | Takes `{"device_code": "…"}` and returns `pending`, `expired`, `denied`, or `authorized` with the token and the app's public key |
| `GET /healthz` | Says whether the relay is running |

## Run it

You need Docker, and an HTTPS proxy such as nginx, Caddy or Traefik.

1. In this folder, copy `.env.example` to `.env` and fill it in:

   ```sh
   cp .env.example .env
   chmod 600 .env
   ```

2. Start the relay:

   ```sh
   docker compose up -d --build
   docker compose ps        # must say "healthy"
   ```

3. Send your HTTPS address to `127.0.0.1:8080`, as described below.

## Behind your HTTPS proxy

The proxy must tell the relay who the visitor is, in the `X-Forwarded-For` header.

- **nginx:** `proxy_pass http://127.0.0.1:8080;` and `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`
- **Caddy:** `reverse_proxy 127.0.0.1:8080` is enough.
- **A proxy in Docker:** connect it to the `relay` network, send it to `relay:8080`, and set `RELAY_TRUSTED_PROXIES` to its address on that network. Give it a fixed address there, and remove the `ports` lines from `compose.yaml`.
- **A service such as Cloudflare in front:** add its networks to `RELAY_TRUSTED_PROXIES` too. Otherwise the relay sees Cloudflare's address instead of the visitor's.

The relay believes this header only from the addresses in `RELAY_TRUSTED_PROXIES`. Keep the `127.0.0.1` in `compose.yaml`: without it, someone could reach the relay without the proxy and may appear to be it.

## Choose who can use it

`RELAY_ALLOWED_IPS` lists the addresses that may log in, seen from the relay. To find your Silo server's address, run this on that server, then look at the relay's log:

```sh
curl -X POST https://your-relay.example/v1/device
docker compose logs relay    # on the relay's server
```

- `client=203.0.113.7`: this is the address to add.
- `connection=…` with a message about `RELAY_TRUSTED_PROXIES`: the proxy's address is missing from that setting. **Don't** put this address in `RELAY_ALLOWED_IPS`.

After changing `.env`, run `docker compose up -d` again. To open the relay to everyone, set `RELAY_ALLOWED_IPS=*`.

Each address can start 5 logins per minute.

## Settings

| Setting | Required | Meaning |
|---|---|---|
| `BETASERIES_CLIENT_ID` | yes | The app's key |
| `BETASERIES_CLIENT_SECRET` | yes, or the next one | The app's secret |
| `BETASERIES_CLIENT_SECRET_FILE` | | A file that holds the secret, such as a Docker secret |
| `RELAY_ALLOWED_IPS` | yes | Who may use the relay, or `*` |
| `RELAY_TRUSTED_PROXIES` | behind a proxy | Addresses of your HTTPS proxies |
| `RELAY_ADDR` | | Where the relay listens, `:8080` by default |
