# PV–Chat erasure integration acceptance — December 22, 2026

Result: **passed locally**. This is a synthetic acceptance test, not a production
rollout or a claim that every legacy store can be erased automatically.

## What was exercised

The test started real PV HTTP handlers on loopback with disposable TLS certificates,
required authenticated TLS 1.3 using the configured hybrid group, compiled the actual
`natara-client` bridge, and invoked Chat's real `PVClient`, `ErasureWorker`,
`ErasureJournal` and `ErasureStores` from a separate Python process. No HTTP or
queue stub replaced the connection between PV and Chat.

| Check | Result |
| --- | --- |
| Linked account deletion through the private Natara API | Account erased; Chat and visited-game tasks committed. |
| Chat worker connection | Actual private mTLS bridge connected successfully. |
| Partial processing interrupted before acknowledgement | Old attributed prompts, derived transcript context and closed feedback erased; operation cleanup deliberately interrupted. Chat receipt stayed pending and PV job stayed leased. |
| Worker restart after lease expiry | A fresh Python process reclaimed the same durable job and resumed from the local journal. |
| Completion | Remaining old operation receipt erased; PV request status reported Chat completion. |
| Isolation | Other player's prompts/feedback and subject's post-cutoff prompts/replies/feedback/operation survived. |
| Duplicate invocation | Completed task was not redelivered; retained fixture state stayed correct. |
| Game recipient | Its separately authenticated claim returned only PVID, without Discord ID or a shared Chat delivery ID. |
| Supporting Chat regression suite | 52 targeted queue, feedback, scene and quota/outage tests passed. |

Fault injection deliberately interrupts Chat at its operation-cleanup boundary via
a synthetic exception after earlier stores have committed. This tests partial
progress and a restarted consumer, not an operating-system power loss. Five-second
leases were used locally to exercise redelivery without a long wait.

## Scope and isolation

All accounts, database files, transcript content, certificates and keys were
created in temporary directories and removed by the test. The child environment
excluded application credentials and production endpoint configuration. Chat's
runtime config was not loaded. There were no Discord, OpenAI, Azure or production
requests. No Chat source changes were made in this test run.

The fixture uses attributable records, an empty facts store, no evidence hold,
no private configuration gap, and no real Discord export attachments. The worker's
memory-scrub/export callbacks are isolated test callbacks. Live Discord interactions,
provider-held copies, real ambiguous legacy records, deployment configuration and
full-VM disaster recovery remain outside this acceptance. The separate off-VM
journal and restore reconciliation are still pending.

## Reproduce

Use the working Chat implementation and its already provisioned Python environment.
The test skips unless explicitly enabled; it does not install dependencies.

```powershell
$env:BLUSTONE_CHAT_E2E_PATH='D:/blustone-chat'
$env:BLUSTONE_CHAT_E2E_PYTHON='D:/blustone-chat/.venv/Scripts/python.exe'
& D:/blustone-transport/.tools/go/bin/go.exe test ./internal/player `
  -run '^TestChatQueueEndToEnd$' -count=1 -v -timeout 120s
```

The reusable harness is [the Go integration test](../internal/player/chat_queue_integration_test.go)
and [the Python fixture/worker driver](../tools/test_chat_queue_worker.py).
The driver imports only the selected Chat source checkout and uses its supplied
temporary state directory, never the real Chat state directory.

Supporting tests were run with Chat's Python 3.13.15 environment:

```powershell
# From the Chat checkout:
./.venv/Scripts/python.exe -m unittest test_service_messages test_player_feedback test_scene_service test_quota_outage
```

## Source provenance

Tested uncommitted working-tree implementations after Platform-V `45d24c1` and
Chat `729d16c`. Those commit IDs alone do not contain the tested queue changes.
Relevant Chat source hashes at the tested checkpoint:

- `chat_erasure.py`: `2832a8e4d1fde041ba7cb49b637fac432c2b91a1379b9a2ec8c1e5cefe4a73e0`
- `erasure_stores.py`: `fb053a63412ce1cdd9ef06ff2e47cfbd89562c495161a7246e32eb42a7830a88`
- `pv_commands.py`: `934e02462797279f7abeb847c94dfc44a89f25029fca214613b1218d6d7e9802`
- `player_feedback.py`: `22c27f6cb6fbb7b5a1bafc80f12f980a9f03360f7cf945b68853c4f0de559fae`
- `scene_logging.py`: `d61dbdcaf0beb64f928a052c2c899f1c81073b84885713dd857becdba589e7ce`
- `test_service_messages.py`: `4e32b3714b726d0df281907bd2346932162356ea05bc5d9c042e84049e3d0f4f`
