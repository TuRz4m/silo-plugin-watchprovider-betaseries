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

3. Send your HTTPS address to `127.0.0.1:8020`, as described below.

## Behind your HTTPS proxy

The proxy must tell the relay who the visitor is, in the `X-Forwarded-For` header.

- **nginx:** `proxy_pass http://127.0.0.1:8020;` and `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`
- **Caddy:** `reverse_proxy 127.0.0.1:8020` is enough.
- **Nginx Proxy Manager:** see [below](#nginx-proxy-manager).
- **Another proxy in Docker:** connect it to the `silo-relay` network with a fixed address, such as `172.30.77.10`, and send it to `relay:8020`. Set `RELAY_TRUSTED_PROXIES` to that address, and remove the `ports` lines from `compose.yaml`.
- **Cloudflare in front of your proxy:** never put Cloudflare's networks in `RELAY_TRUSTED_PROXIES`. Its customers can send requests from them, with any address they like. Let your proxy find the visitor instead, and accept connections only from Cloudflare. In nginx:

  ```nginx
  # One line for each network on https://www.cloudflare.com/ips
  set_real_ip_from 173.245.48.0/20;
  real_ip_header CF-Connecting-IP;
  proxy_set_header X-Forwarded-For $remote_addr;
  ```

The relay believes this header only from the addresses in `RELAY_TRUSTED_PROXIES`. Keep the `127.0.0.1` in `compose.yaml`: without it, someone could reach the relay without the proxy and may appear to be it.

### Nginx Proxy Manager

These steps are for Nginx Proxy Manager in Docker, on the same machine as the relay.

1. Connect it to the relay's network with a fixed address. In **its** `compose.yaml`, keep the networks it already has and add this one:

   ```yaml
   services:
     app: # the name of your Nginx Proxy Manager service
       networks:
         default:
         silo-relay:
           ipv4_address: 172.30.77.10

   networks:
     silo-relay:
       external: true
   ```

   Start the relay first, since it creates the network. Then run `docker compose up -d` for Nginx Proxy Manager.

2. In the relay's `.env`, set `RELAY_TRUSTED_PROXIES=172.30.77.10`, then run `docker compose up -d`.

3. Add a proxy host with your domain, scheme `http`, forward hostname `relay` and port `8020`. In the **SSL** tab, request a certificate and turn on **Force SSL**.

4. In its **Advanced** tab (the gear icon in recent versions), paste:

   ```nginx
   set_real_ip_from 127.0.0.1;
   ```

   Don't skip this. By default, Nginx Proxy Manager lets visitors that come through Cloudflare or Amazon CloudFront give any address they like, so they could pretend to be your Silo server. If you use Cloudflare's proxy for this domain, paste the Cloudflare lines above instead, without the `proxy_set_header` line.

## Choose who can use it

`RELAY_ALLOWED_IPS` lists the addresses that may log in, seen from the relay. To find your Silo server's address, run this on that server, then look at the relay's log:

```sh
curl -X POST https://your-relay.example/v1/device
docker compose logs relay    # on the relay's server
```

- `client=203.0.113.7`: this is the address to add, **if it is your Silo server's own address**. To be sure, send the same request from another network, such as a phone without Wi-Fi: the log must show a different address. If it doesn't, the proxy hides its visitors, and adding the address would let everyone in.
- `connection=…` with a message about `RELAY_TRUSTED_PROXIES`: the proxy's address is missing from that setting. **Don't** put this address in `RELAY_ALLOWED_IPS`.

After changing `.env`, run `docker compose up -d` again. To open the relay to everyone, set `RELAY_ALLOWED_IPS=*`.

Each address can start 5 logins per minute, and all addresses together 60.

## Settings

| Setting | Required | Meaning |
|---|---|---|
| `BETASERIES_CLIENT_ID` | yes | The app's key |
| `BETASERIES_CLIENT_SECRET` | yes, or the next one | The app's secret |
| `BETASERIES_CLIENT_SECRET_FILE` | | A file that holds the secret, such as a Docker secret. Keep it outside this repository |
| `RELAY_ALLOWED_IPS` | yes | Who may use the relay, or `*` |
| `RELAY_TRUSTED_PROXIES` | behind a proxy | Addresses of your HTTPS proxies |
| `RELAY_ADDR` | | Where the relay listens, `:8020` by default |
