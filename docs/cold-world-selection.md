# Cold login and world selection

BlueStacks Pie64, instrumented account lab, Android build 28010 (2.8.0.1).
A fresh synthetic hosted sign-in on World 30 sent srv_id 30 and received
account success. The lab was stopped during resource loading, before entry
into gameplay. No app data was cleared between launches.

Each test force-stopped only the lab app and started its activity without
user input. The local observer recorded the decrypted account request and
withheld its response. Every launch requested discovery and key exchange,
then automatically submitted credentials to /v2/account/Login with srv_id
**0**. No world selection was required before that request.

| Case | auto_login | Ordered IDs | Recommended | Login ID | Runs |
| --- | ---: | --- | ---: | ---: | ---: |
| A | 1 | 10, 20, 30 | 30 | 0 | 2 |
| B | 0 | 10, 20, 30 | 30 | 0 | 2 |
| C | 1 | 10, 20 | 10 | 0 | 1 |
| D | 1 | 110, 120, 130 | 130 | 0 | 1 |
| E | 1 | 10, 20, 30 | 10 | 0 | 1 |
| F | 1 | 10, 20, 30 | 30 | 0 | 1 |

All states were 1 except World 30 in F (state 5). Order was A B C D E F A B.
Recommendation was supplied via client_option.recommend_server.

In two further cold starts (B then A), a local observer mapped the single
zero to World 10 before forwarding to the local PV fixture. The backend
accepted the saved credentials and returned srv_id 10 in both cases. The
client then sent /pv_tracker/MarkAP with srv_id 10 and showed resource
loading. The tracker fixture returned code 3. This test ends at the outbound
tracker request. It does not establish game entry, behavior after a completed
world visit, stock APK equivalence or warm resume behavior.

Keep stable IDs. Treat zero on Login as an unresolved choice for this flow.
The PV player service now resolves zero at Login using the authenticated
player's preference or last world with normal admission checks. Explicit
nonzero selections remain authoritative. These results do not establish a way to force the native picker.

Private evidence under .tools/auto-world includes the lab.py and resolve.py
fixtures, run-k8oed_92/events.jsonl and run-gj86y57j/events.jsonl. These
local artifacts and synthetic account databases are excluded from Git.
