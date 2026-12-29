> Prototype baseline design. See INTEGRATION.md for the later durable control and enrollment-only runtime stage; no real transfers are enabled.

# DriveCloud V2 encrypted multipart database backup — isolated protocol candidate

## Status / deployment gate

The old scheduler, start, toggle and restore routes must stay disabled. The separate
`legacy-backup-safety-gate.patch` is the deployable safety correction. This protocol
package is **not registered with the web server, Telegram, scheduler, or restore
workflow**; tests use only synthetic SQLite data and a fake storage adapter.
Do not enable the old implementation or present this package as an operational
backup feature.

The old code rejected any ZIP larger than one Telegram document; silently fell
back from VACUUM to a raw live SQLite copy (possible missing WAL state);
ignored multiple copy/archive failures; packaged master.key and database together
without backup encryption; and restored ZIP thumbnails and live database/key
before validating a complete restore. Old backups and messages must not
be deleted or overwritten by an upgrade. Treat the old group as potentially
able to read those historical backups, review access separately, and plan
credential rotation deliberately, not blindly during migration.

## What is backed up

A transaction-consistent SQLite snapshot of application data (users, file
metadata, configuration, encrypted credentials, etc.), not a second copy of
every file held in Telegram. A past DB cannot recreate Telegram messages deleted
since that snapshot; metadata and current remote object availability are distinct.
Thumbnails are a regenerable cache, not included. The prototype requires the
supported encrypted SQLite schema, actual file references, successful integrity
and foreign-key checks, and at least one authenticated encrypted record under
the original database key. V1/legacy plaintext ZIP conversion must be a separate
trusted local offline migration, never a live upload-and-replace endpoint.

## Format and resource bounds

- Each new snapshot gets a CSPRNG random 128-bit backup ID. A production job
  must persist its reservation ID/state before the first remote call (see below).
- SQLite online backup uses a pinned read transaction, page-count/page-size
  ceiling, stepped copies, context deadlines, no raw copy or WAL fallback.
  The private staging dir is created owner-only on Unix or with a protected
  DACL on Windows, rejecting reparse paths and retaining directory handles.
  No recursive cleanup; only exact owned staging files.
- Default plaintext part 8 MiB; configurable bounded size up to 32 MiB.
  Default database ceiling 32 GiB, maximum 4096 parts, manifest at most 4 MiB.
  This is a bounded initial implementation, not unlimited DB size. No allocation
  scales with the whole snapshot; parts stream sequentially.
- Generate a separate random 32-byte backup recovery key (not the DB master
  key, not an account password). Persist/export securely outside database,
  job logs, and Telegram. For automatic backups an owner-only service secret
  must be available after restart; user must keep an independent recovery copy.
  Losing all copies of the recovery key makes encrypted backups unrestorable.
- Use HKDF-SHA256 with random backup ID salt and distinct purpose labels
  to derive AES-256-GCM keys for ordered parts vs manifest. Fresh random
  96-bit GCM nonce per document. AAD includes version, backup ID, installation
  owner, verified Telegram account, typed configured peer and part index.
  Telegram sees only opaque versioned markers and ciphertext.
- Each part is encrypted and hashed; the returned exact positive
  message/document reference is read back with expected marker/scope and
  ciphertext SHA-256/size checked. The encrypted authenticated manifest
  binds order, exact references, plaintext and ciphertext lengths/hash,
  whole snapshot hash, original DB master key (encrypted within this
  manifest only), snapshot time and metadata counts.
- Commit manifest **last**, read it back, and only then return a verified
  receipt. Failure returns no success receipt. Retry once only when the adapter
  proves a write definitively did not reach the remote service. For all uncertain
  sends, timeouts, verification failures, or scope changes, stop. No promotion,
  automatic resend, or remote deletion of partial artifacts.
- Restore requires the independent recovery key, receipt and exact storage scope.
  Manifest must authenticate; validate format and bounds, references, order,
  part hashes/AEAD, full DB hash and metadata counts. Then validate staged
  SQLite database integrity, foreign keys, expected physical tables/columns,
  encryption schema and original DB key against all nonempty encrypted
  credential/session rows. Wrong key or any invalid/missing part fails closed
  and removes the specific partial staged file. The output is a new isolated
  database, never installed over the active DB. Master key exists only in
  memory at protocol return, never as a plaintext remote document or log.

## Required production integration and catalog design

This package's Store interface is not a Telegram implementation. Before
release the adapter must establish installation-owner identity independently of
a mutable username, pin verified main account/session generation and typed
Telegram group/channel, and reject changes before and after each RPC. Never
reuse the ordinary ID-only message cache, never search arbitrary messages or
fall back to bots. Send opaque exact marker via document/ForceFile; verify
positive message+document IDs, exact typed peer, independent marker, outgoing
authorship/time, expected size and independently streamed hashes. Adapter must
enforce maximum read size and context cancellation before allocating data.
No raw credentials or identifiers in logs. An uncertain Telegram result
needs scoped exact-marker reconciliation, not a new blind backup send.

Production reservation/catalog is **not implemented** in this prototype.
The current Create helper generates a fresh backup ID internally; production
must refactor it to take a durable reservation persisted before the first send
so crash/uncertain outcomes are recoverable without duplicate retries.
Keep a protected local recovery catalog independent of the backed-up DB, with
atomic durable replacement and exported locator receipt. Each job states
reserved / snapshot / uploading n of m / verifying / encrypted manifest
committed / failed-definitely / needs reconciliation. Record known remote
references only after verification; uncertain manifest requires exact ID
recovery before promotion. Failed/partial jobs are not "successful backups."
Persist no unencrypted manifest or DB key. Record sanitized reason codes only.

Admin-only web page, private no-store, fresh authenticated session, CSRF/recheck
authorization for changes. Use the manifest Summary projection (backup ID,
snapshot time, actual DB snapshot bytes, active stored file-metadata count,
logical bytes referenced by those file rows, encrypted part count). Do not
show account/group IDs, credentials, or label metadata bytes as copied
Telegram contents. Show status verified-at-creation vs manifest-authenticated
vs freshly restore-verified; an old receipt is not proof that every remote part
still exists. Historical versions are independent. Daily scheduler starts only
if configured key + verified scope + resource budget + no conflicting transfer
+ storage healthy; one durable active job, application lifecycle context,
bounded backoff, no automatic retry of unresolved sends. Keep all confirmed
versions initially; no automatic remote deletion or retention pruning. Consider
optional explicit retention separately only after independent ownership and
reference proof with confirmation.

Production must preflight free disk and reserve a hard staging quota including
SQLite WAL/temporary overhead; the stable page-count cap bounds snapshot data
but not concurrent WAL growth by other application writers. Delay snapshots
during bulk imports, bound WAL pin and CPU/network. Ensure SQLite destination
cannot alias active/source path. Audit crash recovery of owner-only plaintext
staging files. Cross-platform review and actual tiny encrypted synthetic
Telegram roundtrip required, not a real DB first.

## Offline restore apply gate (not implemented)

Download/validate into isolated stage, show summary/compatibility and explicit
operator apply decision, never restore to live connection. Quiesce all requests,
tasks and cleanup workers; verify consistent current DB+key rollback pair;
recheck stage file identity/hash and key; install offline using same-filesystem
atomic promotion plus durable transaction/journal for DB+key pair and rollback
on any failure. Never remove live WAL/SHM before a verified checkpoint and
closed connections. Clear/quarantine historical upload jobs, cleanup outbox,
stale sessions/share sessions and pending operations before allowing Telegram
mutations. Verify exact original Telegram storage account/peer and current
availability separately; restored historic remote references must not cause
deletion of newer/other-owner messages. Restart only after database integrity,
schema/key checks and rollback rehearsal. Until this exists, provide validation
only, not a "restore succeeded" claim.

## Synthetic checks

Real SQLite fixture with committed WAL changes and synthetic encrypted
settings/session (not user data), tiny forced multipart boundary, fake exact
scoped store. Roundtrip bytes+key, independent versions retained, authenticated
catalog summary, invalid keys and scope, missing/corrupt/wrong marker/reference,
tampered authenticated manifest order/length/summary/hash/key, timeout and
uncertain writes/commit, only definite-not-written bounded retry, wrong DB
key and size limit, legacy plaintext/FK failure, concurrent transaction
consistency, protected Windows ACL and direct/parent junction rejection.

No actual Telegram calls, credentials, live database, user files, or VPS
operations are part of these tests.
