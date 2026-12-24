## Execution modes

Use one container with no command override for normal SQLite operation. The same image supports these Docker Compose command values.

| Command | API | Scheduled work |
|---|---|---|
| omitted or `["serve", "--with-workers"]` | yes | yes |
| `["serve"]` | yes | no |
| `["worker"]` | no | yes |

Use exactly one scheduler per database. If separating roles, pin the same image digest and settings. Keep SQLite on a single host with local storage. Do not mount SQLite across a network. Stop the old scheduler before starting another and avoid overlapping migrations. Split processes have separate connections and can encounter writer contention. Prefer combined mode for live service.

Platform-V workers run registry health checks and audit retention. With PLAYER_FEATURES enabled they also schedule notices, complete pending deletions and perform player housekeeping. PLAYER_WORKER_CONCURRENCY limits these three player tasks to 1 (default), 2 or 3 at once. Each task runs at most once concurrently. Registry probes have their own bounds. Shutdown cancels the timers and waits for active tasks before closing storage.

Worker-only requires registry mode (set NATARA_LISTEN_ADDR as the registry switch even though no socket is opened). Provide the same database paths, storage key, server settings, owner bootstrap, health policy and player settings. Allow access to profile storage when cleanup is enabled. No listener certificates, Discord OAuth secret or export signing key are needed by these tasks. Disable API HTTP probes for worker-only. Request-bound operations and the in-memory device observation collector, including its retention loop, stay with the API.

API-only without a worker will leave health results stale and scheduled work pending. These switches control existing tasks. They do not migrate the PV outbox, claim external broker jobs or change backup scheduling.
