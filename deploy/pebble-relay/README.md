# Pebble Relay Deployment

Stateless dual-transport relay (`UDP :3478` + `HTTPS/WSS :443 -> :8443`) for `pebble` QUIC mesh peers traversing strict NATs or UDP-blocked mobile/corporate networks. All forwarded payloads remain end-to-end encrypted Ed25519 QUIC ciphertext; the relay cannot inspect traffic or forge peer identities.

## Ports & Endpoints

- `3478/udp`: High-throughput stateless UDP relay (`--udp :3478`)
- `443/tcp` -> `127.0.0.1:8443`: HTTPS/WSS fallback (`--http 127.0.0.1:8443`, endpoints `GET /relay` and `GET /healthz`)

## Option 1: systemd Binary

1. Copy the Linux `pebble` binary to `/usr/local/bin/pebble` and chmod `+x`.
2. Optionally set an auth token in `/etc/pebble-relay.env`:
   ```sh
   PEBBLE_RELAY_TOKEN=replace-with-random-secret
   ```
3. Install and start the unit:
   ```sh
   sudo cp deploy/pebble-relay/pebble-relay.service /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now pebble-relay
   ```
4. Terminate TLS in front of `127.0.0.1:8443` with Caddy or Nginx (e.g. `caddy reverse-proxy --from https://relay.example.com --to 127.0.0.1:8443`).

## Option 2: Docker Compose

```sh
cd deploy/pebble-relay
PEBBLE_RELAY_DOMAIN=relay.example.com PEBBLE_RELAY_TOKEN=replace-with-random-secret \
  docker compose --profile caddy up -d --build
```

## Verify Health & Connectivity

```sh
curl -fsS https://relay.example.com/healthz
```

Configure Hub (`bots.json` `mesh` section):

```json
"mesh": {
  "relayAddr": "udp://relay.example.com:3478,wss://relay.example.com/relay",
  "relayToken": "$PEBBLE_RELAY_TOKEN"
}
```

Test from a remote machine:

```sh
pebble mesh ping --relay "udp://relay.example.com:3478,wss://relay.example.com/relay" <peerID>
```
