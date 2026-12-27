# Secure backup enrollment/integration candidate (not a production backup release)

This incremental candidate builds on the independently tested
`legacy-backup-safety-gate.patch` and `encrypted-backup-prototype.patch`.
The legacy backdoor remains locked. The candidate dependencies are the prior
media + ordinary storage-generation safety changes; the new Telegram adapter
only consumes that immutable verified scope/main API, never ordinary media
location cache or bot fallback.

## Implemented in this candidate

- Owner-private, separately persisted SQLite control catalog, one-process
  lock, independent installation identity. The recovery key is an independent
  32-byte random secret, locally wrapped with a distinct derived service key,
  stored outside the application database. The original DB key is present
  only inside the encrypted authenticated remote manifest. No key in logs,
  catalog output or locator exports.
- One-time key configuration, explicit independent copy acknowledgment,
  re-enter saved recovery key before enabling any daily backup. Auto off by
  default. No key rotation path that would invalidate previous backups.
- Durable reserved job ID and each exact send intent (marker, expected length,
  ciphertext hash) BEFORE attempting upload; no blind retry across restart.
  Verify readback before allowing next chunk/commit. Ambiguous send leaves
  unresolved state and blocks future automatic and manual reservations until
  explicitly reconciled. No manifest attempt = incomplete, not successful,
  preserve remote partial artifacts. A possibly sent manifest is reconciled
  by known exact reference or unique scoped opaque marker and full ciphertext
  hash, then complete isolated restore. No deletion capability.
- Strict Telegram adapter: pinned main account/session generation and typed
  exact configured peer, out/matching author (self dialog exception only for
  exact own self/outgoing with no forwarding), exact opaque caption and .bin
  document filename, positive exact message and document IDs, timestamp bounds
  for sends/reconciliation, ForceFile, no raw DB names, bounded streaming
  document length, full ciphertext SHA checked before receipt, no bot fallback.
- Durable independent daily versions; no auto retention deletion. Admin
  catalog lists snapshot time, actual DB bytes, active file-metadata count,
  logical referenced bytes, encrypted part count, state; no raw Telegram
  identity or credentials exposed. Independent locator explicit download.
  Backup is database metadata/configuration, NOT a second copy of stored
  Telegram files. Historical metadata does not recreate deleted remote files.
- Private stage bounds: stable SQLite snapshot page-count ceiling; exact
  per-part/whole hashes and restore limit; free space precheck at least 3×
  snapshot +64MiB reserve (Windows caller quota/free bytes); optional workload
  guard at each SQLite copy step and pre-send. OS-level hard volume quota
  and concurrent-WAL/growth reserve must be separately configured and verified
  before real transfers. No raw SQLite copy or unbounded ZIP extraction.
- Admin protected API, recheck current cookie-authenticated administrator
  (Basic auth alone not sufficient); CSRF, exact configured Origin, direct
  TLS or explicitly validated loopback TLS proxy; direct local HTTP loopback
  only. Bounded JSON key input, no key echo/caching, no raw errors.
  Asynchronous start returns 202/ID only after durable reservation.
  Validate restore into new private stage and discard it; never write the active
  database/key or restart. Responsive Vietnamese/English UI includes private
  browser Web Crypto recovery-key generation/export, confirmation, automatic
  preference, history, restore verification, exact reconciliation and locator.
- Existing router registers the secure endpoints but with nil service by
  default; old endpoints remain admin-only 503. Candidate runtime only
  opens separate control catalog with explicit
  `DRIVECLOUD_BACKUP_V2_ENROLLMENT=1` and
  `DRIVECLOUD_BACKUP_V2_ORIGIN=http://localhost:8197` (actual approved local
  origin), or a validated HTTPS origin. If an actual reverse proxy is local
  and reviewed, explicit `DRIVECLOUD_BACKUP_V2_LOOPBACK_TLS_PROXY=1`. No
  production transfer flag exists; runtime hardcodes TransfersApproved=false
  and Admitted=false. UI candidly states transfer verification pending.
  Startup without opt-in has no key/disk/network effects.
  Main closes candidate catalog/control workers on shutdown before active DB
  shutdown. No live apply endpoint exists.

## Actual encrypted Telegram synthetic E2E gate — not executed here

Requires explicit root/user authorization of the test destination and the
synthetic-only append, because Telegram is external storage. Never run an
actual database backup as the first verification.

1. Keep V1 VPS and its Telegram config/session untouched. Prefer a dedicated
   private QA Telegram group/account, newly authorized in isolated local QA
   runtime, with only test access; do not switch the production configured
   group. If user explicitly chooses existing storage group, approve only
   bounded synthetic encrypted parts + single manifest appended under a new
   CSPRNG opaque marker, no existing message access/deletion, no VPS action.
   Since local production server is stopped, root coordinates a separate
   scoped runtime; require user authentication if needed, never extract or
   export existing session credentials.
2. Create a tiny synthetic SQLite fixture under the approved local project
   directory, approximately 0.3–1 MiB. Fake metadata (non-user names),
   fake sensitive setting + fake session encrypted under a random **test-only**
   database master key, fake file count/bytes, committed WAL row. The DB used
   to authenticate the Telegram client is separate and must **never** be
   selected as the backup source. Generate separate random test-only recovery
   key. Keep test keys in process memory or private local fixture; never
   display raw key in chat/logs. Scope ID independent of user/production DB.
3. One verified main-account typed peer session, test-only control catalog,
   private stage, bounded worker/time, 64KiB–256KiB mock multipart threshold
   below fixture file size. Check account and config generation before/after
   each RPC. Authorize exact maximum number of new encrypted documents
   based on fixture size + one manifest, no remote delete. Stop on any
   uncertainty, do not retry ambiguous send. Verify every exact part readback
   plus encrypted manifest committed last. No plaintext database/master
   key sent anywhere. Verify final received document lengths/hash independently.
4. With separately held test recovery key and locator, download only exact
   those new objects, decrypt into a fresh private stage, verify per-part
   authentication/order/length/hash, full database hash, SQLite integrity,
   FK, schema and key checks, compare full staged bytes and synthetic WAL
   row/metadata to snapshot. Open read-only isolated restored test database,
   never boot/replace V1/V2 database. Wrong key and one missing/corrupt part,
   generation switch, duplicate/outgoing author mismatch and timeout tested
   in deterministic mock tests rather than modifying real Telegram.
5. Record sanitized outcome: verified part count, exact matching byte length,
   hash equality, successful synthetic SQLite checks, backup generation and
   elapsed time; no raw credentials or sensitive Telegram identifiers.
   Catalog marks verified at creation; later stage restore validation timestamp recorded durably
   separately. Keep synthetic remote append as authorized or ask separately
   about cleanup (no automatic deletion). If author metadata is hidden by
   Telegram or message format differs, keep unknown state and stop; do not
   weaken author/peer/marker requirements or blind retries.
6. After actual synthetic acceptance, separately review/implement hard staging
   disk/WAL quota, durable private orphan cleanup and traffic coordination;
   production activation must recheck actual configured storage scope,
   initialized secure key and user's independent recovery copy. Production
   enrollment must use HTTPS or reviewed loopback-only local connection;
   user performs key save/re-entry themselves on secure UI, no chat secrets.

## Remaining release gate

- Real encrypted Telegram synthetic E2E and cross-platform runtime integration
  not yet operationally verified. Current candidate uses real Go HTTP
  route/core tests and deterministic exact scope/message fake storage.
- Implement independent disaster-recovery locator import/offline tool for
  a fresh installation with exported key + original authorized Telegram access.
  No live database/key promotion yet. This remains a deliberate offline service
  maintenance operation with verified current rollback pair, atomic promotion,
  session revocation, quarantine of stale upload/outbox/cleanup jobs and
  validation of exact original remote scope and actual remote file existence.
- Full production resource admission: reserve real volume quota and WAL
  headroom independent of app; guard actual active transfer jobs and new
  upload admissions during snapshot. Current bounded snapshot/page bytes and
  free-space checks do not constrain unrelated concurrent filesystem writers.
  Owner-private abandoned plaintext stage dirs after a crash need reviewed
  exact marker/identity-based cleanup; do not recursively remove arbitrary
  paths.
- Key rotation and recovery of lost local catalog via independently exported
  locator remain separate tasks. Unknown manifest without unique exact
  evidence stays blocked; operator decision to abandon needs separate explicit
  workflow, never automatic cleanup or duplicate resend.
- Legacy V1 plaintext ZIP must be converted only in trusted local offline
  staging with original key and consistent database/WAL validation. It is not
  accepted by the legacy live restore endpoint, and remains a migration concern,
  not an authorization to send actual credentials to Telegram.

## Upgrade / temporary legacy schedule pause

- The old V1 automatic-backup preference is not an authorization to use the
  encrypted V2 engine. Legacy backup/restore paths stay disabled even if the
  old setting remains true. A temporary pause before upgrading does not
  erase the user's desired future schedule; record that intent only in a
  protected maintenance handoff, without exposing production settings.
- If a rollback to an unsafe legacy release is ever required, keep the
  previously approved pause in place. Verify it before startup; do not
  automatically restore the old toggle or use unverified legacy backups.
- The new engine requires independent recovery-key enrollment and confirmation,
  real encrypted roundtrip acceptance, and a new explicit admin schedule opt-in.
  Historical entries remain intact, but are not presented as verified new
  encrypted backups.
