# Connecting transport

Keep discovery, account storage and transport sessions separate. Infrastructure sends public traffic to transport; transport forwards protected account forms to this backend after authentication and decryption, then encrypts and signs the logical response.

Merge this fragment into the adapter routes configuration, preserving the other backends and routes:

```json
{
  "backends": {
    "accounts": "https://accounts:8090"
  },
  "backend_tls": {
    "accounts": {
      "ca_file": "/run/secrets/accounts_ca",
      "cert_file": "/run/secrets/accounts_adapter_cert",
      "key_file": "/run/secrets/accounts_adapter_key"
    }
  },
  "routes": [
    {
      "path": "/v2/account/RegisterGuest",
      "backend": "accounts",
      "protected": true,
      "response": "envelope",
      "replay_guard": true
    },
    {
      "path": "/v2/account/Login",
      "backend": "accounts",
      "protected": true,
      "response": "envelope"
    }
  ]
}
```

Use `envelope` because this backend already returns `result_code` and `ret_data`. Both routes remain protected on the public wire. Guest replay protection is explicit; ordinary login remains unguarded. Multiple adapters must use the same session service and equivalent route destinations so they share registration replay state.

Use durable SQLite response caching in transport when completed registration responses must survive session-service restarts. Memory response caching intentionally loses cached credentials on restart and triggers authenticated recovery rather than redispatch. Even durable replay storage and account storage are separate transactions: a backend commit followed by a lost response remains uncertain. Transport must prevent another backend registration under that uncertain request; restarting into a new context can leave an unreachable guest account, which is an accepted limitation of this initial design.

Use HTTPS and the adapter-side per-backend client certificate settings even on the private container network. The account service's three `TLS_*` variables are wired in Compose. Both services require hybrid P-384 + ML-KEM-1024 TLS 1.3 key establishment. Certificates and storage keys belong in deployment secrets. Mount only the leaf keys and trust bundles each service needs, not the development CA private key.

Platform-V implements `/launcher/GetBaseInfo` in a separate handler. Enable `DISCOVERY_FILE` (set by base Compose) and use the unprotected, envelope-preserving transport route in [Discovery](discovery.md). It echoes the installed resource version; selected-world requirements are returned at account login. Infrastructure may instead serve an appropriate static maintenance response. Account responses select the game server from `srv_id`; they do not implement `/lobby/Enter` or any gameplay.

## Private backend readiness probe

Build `go build -o platformv-health ./cmd/platformv-health` for a small standalone probe, or use the repository Dockerfile with `COMMAND=platformv-health`. Configure `HEALTH_CERT_FILE`, `HEALTH_KEY_FILE` and `HEALTH_CA_FILE` with a dedicated trusted client identity. `HEALTH_URL` defaults to `https://accounts:8090/readyz`; override it for the actual private backend origin. The probe requires verified TLS 1.3 with the same hybrid group as the services, rejects redirects and exits nonzero on TLS/configuration/request failure or non-200 status. It prints no credentials or response bodies. This is a backend/database readiness check, not proof of game login or complete service availability. Do not expose decoded backend ports publicly to run it.


## MarkAP compatibility without telemetry retention

Route `POST /pv_tracker/MarkAP` to this backend with `protected: true`,
`response: "envelope"`, and `replay_guard: false`. The Transport platform config
now includes this explicit override. It returns logical success
`{"result_code":1,"ret_data":{}}`; Transport applies the normal protected response
framing. It is not a gameplay operation or a request for account credentials.

The PV handler does not read or parse the AP form, invoke device observation,
write account records, emit account-request payload logs, or retain event data.
Transport still temporarily receives, verifies and decrypts the request to
provide protocol compatibility. Replay protection is off so no tracker payload
or response is retained in the replay ledger/cache. Generic operational metadata
such as HTTP status, timing and service counters remains separate from telemetry
content. Do not enable request-body logging in a proxy or analytics pipeline.

This success response is our compatibility behavior, not a claim that the full
original tracker response contract has been recovered. No public cloud routes
or production services are changed by updating the portable configuration.
