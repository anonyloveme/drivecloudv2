# Supervisor startup and one-time signed A metadata enrollment

This is a reviewed-installation **gate**, not an installer, trust key generator,
GitHub publisher, or upgrade by itself. No web request, daemon startup or socket
activation can initialize missing state, enroll a key, clear a journal or reopen
a maintenance gate. Product A is signed DriveCloud V2 2.0.0/sequence 1, ARM64,
not an old internal version relabeled as a trusted product. Never invoke the
bootstrap command for B or a later release.

## Operator-provisioned inputs (outside any app writable mount)

* Stop/hold prior ingress and verify the actual installed privately healthy A
  instance, exact approved artifact/commit/schema, immutable Docker options,
  data directory and database inode, auth principal, worker and writer evidence.
  The lifecycle adapter's read-only ProveBootstrap must verify the actual
  intended live mount and runtime; a same-device copy or self-reported app
  version is not acceptable.
* Independently validate public release provenance and the pinned Ed25519
  fingerprint through the operator, not through the same untrusted download.
  Root-owned 0400 single-link files with non-writable ancestor directories:
  /etc/drivecloud-updater/policy.json (fixed repo/channel, arm64, A known
  version, sequence, schema, canonical manifest digest, commit and approved
  HTTPS UI origin; state_dir exactly /var/lib/drivecloud-updater/metadata);
  /etc/drivecloud-updater/bootstrap-a-envelope.json (canonical signed A).
  Additional separately reviewed lifecycle host-profile.json and
  bootstrap-a-runtime.json are protected runtime configuration, not release
  trust. Never read signing secrets on VPS or pass them to a command.
* Pre-create root:root 0700 /var/lib/drivecloud-updater and the empty
  metadata, transactions, admission subdirectories, on a native supported
  local ext4/XFS/Btrfs volume. Provision the remaining fixed runtime
  directories according to the host lifecycle contract, separately.
  No mounts accessible to the app may expose these root-only private files.
* Install the previously reviewed supervisor binary at
  /usr/libexec/drivecloud-update-supervisor root-owned and not app writable.
  The independently installed socket and service units are separate from the
  public gateway control. The only accepted service listener is systemd fd3
  with LISTEN_PID of the supervisor, one fd named dc-update-control, actual
  AF_UNIX stream listening on /run/drivecloud-updater/control.sock, owned by
  root:65532 mode 0660. No path, address, bind fallback or command supplied by
  the app. The socket may need provisioned prior to A container startup for the
  exact bind mount; the service cannot start normally without the receipt.
  The host supervisor requires access to its fixed Docker/service controls;
  protect the unit, drop-in directories, helper binaries and socket ancestry.
  The strict supervisor systemd sandbox permits writes only to the already
  provisioned updater state/run directories and the exact durable
  /var/lib/drivecloud-worker-fence directory (atomic state rename and fsync
  need its parent writeable). Do not broaden to /var/lib, /etc or /home.
  Verify the actual A runtime, live DB, backup staging filesystem, app mount
  namespace and their evidence from within the installed unit's real systemd
  mount namespace before approval. ProtectHome=yes hides normal /home paths;
  a live source outside accessible protected paths needs a separate narrowly
  reviewed read-only allowance, not disabling the sandbox. Bind mounts can
  change mount IDs across namespaces; compare exact approved identity in its
  originating namespace, never weaken mount, inode or source checks to pass.
  A daemon-only restart must retain the socket unit's same inode. Stopping
  and restarting the socket unit itself can recreate its path/inode because
  RemoveOnStop=true; the bound application then must fail closed and require
  explicit controlled reconciliation, not automatically trust a new socket.
  Executable tests alone are not evidence of full systemd lifecycle readiness.
* Once root/operator explicitly approves the verified public fingerprint and
  manifest SHA-256, the **one-time** manual invocation is
  drivecloud-update-supervisor bootstrap-a PUBLIC_FP APPROVED_MANIFEST_SHA.
  Both lowercase hex digests identify the exact approved signed A. No private
  key arguments, user-provided path or shell command. The command verifies A,
  independently checks runtime provenance, records a durable root-only 0400
  external claim in /etc/drivecloud-updater/bootstrap-a-claim.json *before*
  journal creation, initializes only missing/empty approved private directories,
  writes the signed A catalog floor and transaction row 1, then checks the
  actual A again before creating a 0400 immutable completion receipt.
  It neither stops/starts a container nor opens the gateway.
* Missing, tampered or partial claim or receipt, existing ledger, wrong
  fingerprint, invalid/expired signed A, unexpected runtime, path, permissions,
  or partial initialization is a hard stop. Do not delete/rename claim files,
  clear state, rerun bootstrap or reset the anti-rollback floor to bypass it.
  An interrupted enrollment requires operator-led examination of exact state.

## Steady state and recovery

No-argument systemd activation validates the completion receipt and original
signature at its trusted observation time, not a newly accepted expired A.
It checks that row 1 of the transaction chain equals that approved A, validates
the current journal and signed catalog, and rejects a catalog floor lower than
the transaction high-water or an equivocation at the same sequence. Runtime
credentials/authorization bind to the actual live data or exact saved job seal.
No automatic transaction replay, restore, public gateway open or re-enrollment
occurs on any restart. A nonterminal prior journal remains held for manual
reconciliation; after the irreversible boundary do not restore old data.

Root compromise, loss/restoration of **all** protected claims, receipts,
policies and both ledgers to a consistent old snapshot, or replacement of the
actual installed runtime is beyond filesystem checks alone. Maintain separate
operator backups and highest approved/public/current deployed identity records.
Before recovery, compare independent sequence, artifact and manifest digests,
trust fingerprint and immutable release history. Never permit rollback or
replacement of training/test fixtures as production evidence. Trust rotation
must preserve the highest verified sequence and requires separate authorization.

Once A is verified privately, opening the public gateway is a separate
operator-controlled, reviewed action with actual ingress/health evidence.
After A installation and health verification, publish B's verified ARM64
artifact to its immutable release and publish the signed protected stable
feed last; leave the first real B application to the authorized admin's
explicit Settings action. No automatic click or apply in provisioning tests.
