# Nexus

Nexus is a Nostr relay written in Go, built on [khatru](https://github.com/fiatjaf/khatru) with SQLite (WAL) storage.

It runs in two modes:

- **Personal mode** — a relay for one person, on your own computer. It accepts events only from your public key, syncs your events from the relays you use (NIP-65 + negentropy, NIP-77), and keeps a local copy that no one can take down.
- **Server mode** — a general-purpose relay with full-text search (NIP-50) and negentropy sync (NIP-77). It listens on localhost unless you set `NEXUS_GO_ADDR`.

Supported NIPs: 1, 2, 4, 9, 11, 17, 22, 28, 33, 40, 42, 45, 50, 77.

### Security notes for operators

- NIP-42 AUTH is supported, but **not required**. Nexus does not restrict who can read events, including DMs (kind 4 and 1059 are readable by anyone who asks). Gift-wrapped DMs (NIP-17) keep content and sender private; legacy kind 4 DMs expose metadata.
- Server mode has no built-in rate limiting. Put it behind a reverse proxy that limits connections and request rates.
- The optional write-policy hook (`NEXUS_GO_SIDECAR_URL`) is **fail-open**: if it is down or slow, events are accepted.
- A profiling endpoint (pprof) listens on `127.0.0.1:6060`, reachable only from the same machine.

## Build

Requires Go 1.26+ and a C compiler (SQLite uses cgo). All dependencies are vendored, so the build works offline.

```bash
CGO_ENABLED=1 go build -mod=vendor -trimpath -o nexus .
```

Cross-platform release builds: `./build-release.sh` (Linux x64/arm64, Windows, .deb).

## Run — personal mode

```bash
NEXUS_OWNER_PUBKEY=<your public key in hex> ./nexus
```

Listens on `127.0.0.1:4869` by default. Add `ws://127.0.0.1:4869` to your Nostr app.

## Run — server mode

```bash
NEXUS_GO_ADDR=0.0.0.0:7779 NEXUS_GO_DATA=./data ./nexus
```

Without `NEXUS_GO_ADDR` it listens on `127.0.0.1:7779`. Put a TLS reverse proxy in front of it. See `contrib/` for a systemd unit and an environment file with every option.

## Configuration

| Variable | Purpose |
|---|---|
| `NEXUS_OWNER_PUBKEY` | Enables personal mode for this public key (hex) |
| `NEXUS_GO_ADDR` | Listen address |
| `NEXUS_GO_DATA` | Data directory (SQLite database) |
| `NEXUS_INFO_*` | Relay identity shown in NIP-11 (name, description, pubkey, contact, posting policy, icon, banner) |
| `NEXUS_NODE_ENDPOINT`, `NEXUS_NODE_GEO` | Announce this node to the network (kind:30166). Off unless set |
| `NEXUS_GO_SIDECAR_URL` | Optional write-policy HTTP hook (server mode) |

## Author

Created by Luciano "Barak" Casalunga for [LiberNet](https://libernet.app).

## License

MIT — see [LICENSE](LICENSE).

---

**Português:** Nexus é um relay Nostr em Go. No modo pessoal, roda no seu computador e guarda uma cópia dos seus eventos que ninguém derruba; no modo servidor, é um relay de uso geral com busca. Compile com `go build -mod=vendor`, rode com `NEXUS_OWNER_PUBKEY=<sua chave hex>` para o modo pessoal. Criado por Luciano "Barak" Casalunga para a LiberNet. Licença MIT.
