# Opt-in guarded V2 staged readiness (initial V1 to V2 migration)

Isolated candidate from exact status-fixed source tree
FD28503DEA6B34E6DE97D12FDA7AB308259544658B4CECB367972C5DFCC7F108.
No live V1 stop, VPS deployment, Telegram connection, account login or media
operation was performed for this build. Normal runtime unchanged unless
explicitly passing --staged-readiness.

## Staged contract

- Linux non-root UID/GID 65532. Existing SQLite clone at /app/data/database.db,
  temp/thumb dirs /app/data/temp and /app/data/thumbs, internal port 8091,
  existing admin/API/log-group configured; fixed root-provisioned /app/control
  root:65532 0770, no symlink/world permission/stale socket. Reject --auth,
  --resetpass and Setup fallback. Root must verify host bind is separate
  verified migrated V2 clone, never original V1 mount. Host port 18091 is
  proposed private loopback before public proxy admission.
- Startup existing encryption preparation and additive migration ledger checks
  still run against verified separate clone; no destructive repair/key
  replacement. Force preserve migration cleanup: no startup stale temp
  deletion, scheduled temp/trash/session/audit/storage-history cleanup,
  Telegram backup or task resume. Outer wrapper rejects ALL public routes
  and methods 503 no-store Retry-After, including status/setup/auth/API,
  File Request/WebDAV/S3/remote workers/WS; no public route exemption.
  Existing memory archive/location cache pruner and WS hub do not admit
  side effects; WebAuthn reads config. Clone schema/local dir setup still
  occurs and root must compare clone data independently before promotion.
- Main userbot only before root promotion, exact existing encrypted main
  session decrypted to private memory, reject missing/invalid session
  instead of recreating auth. Gotd writes buffered in-memory; abort clears
  them. Configure SkipBotPool before InitClient: configured bot client
  objects built using existing valid encrypted bot-session buffers but no
  transports/login/DM connections/ingress until promotion. Max 64 unique
  configured bot sessions, no invalid session deletion, no pre-promotion
  overwrites. Root must independently prove V1 stopped/no concurrent main
  userbot. Actual main auth and exact configured log peer are verified using read-only metadata RPCs without any message send, history access, dialog mutation, file upload or delete before the marker. This does not prove write rights; external root must verify previous V1 capability and authorized postmarker tests. No real Telegram login tested here.
- Private readiness safe booleans: existing admin configured and bcrypt
  hash valid (NOT actual password/session login proof), matching exact
  schema ledger/version/digest, embedded assets, quarantine counts/query
  and zero unquarantined task/receipt or pending external cleanup jobs,
  cleanup/backup held, main TG authorized/running and verified exact storage
  identity/log-peer metadata only (not send rights), main session buffered and all bot objects parked.
  No usernames/passwords/session/Telegram IDs/file data leaked.
- Root-only fixed Unix /app/control/stage.sock, exact UID 0 SO_PEERCRED,
  maximum four clients, canonical fixed newline-framed JSON <=4096B,
  no arbitrary URL/path/command or public route. Root status returns
  safe aggregate proof plus exact runtime version/commit/schema digest and
  one-time random challenge only on private socket. Windows activation
  denied. Linux root peer bind-mount/user namespace permission verification
  remains mandatory; cross compilation is not real socket runtime proof.
- Root external controller MUST durably persist possible-writes boundary
  before sending private promote with exact identity/challenge and external
  journal SHA. App consumes challenge and records local irreversible
  boundary before flushing buffered main session and starting existing
  parked bots exactly once, no second main restart. Each bot authorizes
  and verifies configured storage peer via normal text; only upon success
  flushes its buffered existing session. No legacy invalid bot session
  auto deletion on this path. As soon as a bot starts its update dispatcher
  may create user-file metadata, so irreversible boundary is BEFORE
  app promote, not before public proxy switch. HTTP gate opens only after
  activation succeeds. Failure/timeout/cancel consumes approval, stays
  closed manual-forward-only; no automatic retry or old DB rollback.
  App lifecycle cancellation, private control worker join and staged bot
  client join before DB close; detached ordinary workers after promotion
  are not a comprehensive future update drain adapter.
- CRITICAL combined release issue: new remote broker/worker NewHandler may
  initialize ledger/recovery before public HTTP gate. Exact old status
  NewHandler was pure constructor; combined release MUST defer remote
  worker lifecycle/journal/broker operations explicitly and activate
  only through root promotion callback AFTER external irreversible marker
  and trusted TG admission, before opening HTTP. No env-only workaround
  and no pre-promotion worker actions. Normal runtime retains original
  initialization. Combined bridge implements typed deferred worker lifecycle, one-shot activation and drain serialization. Readiness evidence includes RemoteWorkerParked; no broker token, socket, environment or journal reads before private promotion. Existing unresolved worker journal records refuse activation and require manual forward review; no auto replay/cancel/ack. Staged initial upgrade REQUIRES a configured worker and authenticated read-only capability attestation within five seconds, protocol 1, durable admission, media info/download, torrent, artifact export, torrent upload and owner cookies. The synthetic readiness owner scope has no user credentials or records. Missing, partial, unavailable or untrusted broker fails closed; ordinary nonstaged runtime keeps its optional worker behavior. The root migration controller must independently verify real broker capabilities/attestation before persisting the irreversible marker.

## Private root protocol

Root binds exact root-approved container host control dir to /app/control.
Status request compact canonical JSON in fixed field order, newline:

    {"command":"status","identity":{"version":"","commit":"","migration_digest":""},"challenge":"","external_irreversible_boundary_sha256":""}

Response: private phase, exact identity, safe evidence, random challenge.
Root verifies actual release/source/data/admin/TG readiness; before any
promote, persist trusted external irreversible boundary journal, fsync,
compute digest. Then compact same fields/order, command promote, exact
identity/challenge, external SHA. Response possible_writes_boundary=true,
same external digest, public_http_admitted=true only if activation succeeded.
A lost ack, timeout, error or process restart after external boundary
requires manual forward fix; never automatically replay or reset root marker
because app has restarted/new challenge. Root controls promotion; no user
browser command or endpoint. After app transport gates open, root checks
actual private V2 access and only then promotes separate fixed public proxy.
No rollback of original V1 stale DB after app promotion, even before public
proxy admission. Real source metadata/background writes must be reconciled.

Combined overlay modifies main.go, tgclient/client.go, api/handler.go, api/router.go and api/worker_journal.go. New staged_main.go,
tgclient helper/test, API lifecycle regression tests and stageguard package. No config/GUI changes. The combined exact overlay still requires independently verified integrated build and real Linux staging. Actual Linux staged
boot against verified separately mounted V2 clone, no simultaneous V1 TG,
source data/session equality, real readiness, admin access and private root
socket permissions, complete promotion, shutdown and rollback need separate
authorized real tests; production updater/V1 button remain out of scope.
