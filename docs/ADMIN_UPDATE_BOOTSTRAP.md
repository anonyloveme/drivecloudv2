# DriveCloud V2: enroll the updater once; install normal releases from Settings

This is a **gated runbook**, not a claim that the supervisor is installed. None of the steps below turns a synthetic success into production approval. The product versions in the updater are independent of the app's historical internal runtime/build version.

## Two different changes

1. **A: the installed baseline** (product 2.0.0, sequence 1). A contains the updater UI, app admission and versioned service contract. The privileged root updater, signed-feed trust configuration, gateway and worker hooks are installed separately by the existing, approved maintenance procedure. A cannot install its own prerequisites from an unsigned shell command.
2. **B: the first user update** (product 2.0.1, sequence 2). B fixes the database and encrypted backup feature. The administrator, not the operator or an automated smoke test, makes the first real Apply request. For an unverified remote destination or missing safe staging, the UI must accurately show the specific backup capability as unavailable. A local backup/restore result is not proof of a Telegram send or schedule.

## Before changing the running site

- Freeze and review the checkout, product identity, schema compatibility, exact commit and complete ARM64 executable of A and B. Rebuild the actual V2 UI and legacy share/reset pages from locked sources; do not use empty embeds or fixture assets. Confirm previously working uploads/downloads, permissions, Google Drive and a single Telegram session.
- On synthetic Linux/ARM64 data, exercise the whole path: signed A installed, close origin without changing the public hostname, writer and external broker drain, app close, offline three-tree snapshot, offline candidate, private promotion, verified public reopen, lost-response and rollback cases. Test root peer across the Docker PID namespace and real systemd socket activation. A passing unit suite or cross-build does **not** satisfy this gate.
- Verify signing-key custody and a separate, independent sequence history; never seed sequence zero, print a private key, put signing assets in Git or enroll a public key obtained from the candidate release. The root verifier and signing operator must agree on the independent public-key fingerprint and repo/channel policy.
- Inventory the actual active route, exact deployed container, root-owned control/data locations, image digest, runtime UID/GID, mount dev/inode, schema, free disk/inodes, app/worker controls, and supervisor/units. Every candidate executable must run without root or Docker access. Do not fall back from unavailable facts to the name of a container, a tag or an idle job count. No real release/route change until reviewed.

## One-time installation of A

- Use the previously approved, data-preserving maintenance route (never the not-yet-installed updater) to drain and snapshot the installed pre-A V2. Keep all unrelated services, Cloudflare/Tunnel, existing storage credentials, and old autosend-backup settings unchanged. Refuse to stop if a writer remains.
- Bring the new baseline up on a private fresh copy; keep the original and backup intact. Persist evidence of the last safe rollback and the first boundary that permits real Telegram writes. Never start a second client against the same session. Install the supervisor as a root-owned system service and a **separate non-root** gateway. Neither browser nor V2 receives the Docker socket, keys, helper arguments or arbitrary file paths.
- Root-check the signed A/app asset, immutable runtime pin and matching SQLite bind inode. Install only the verified public key/policy and sequence-1 ledger. Reopen the existing public hostname only after readiness, fenced/released order and actual authenticated checks. Restart of an in-flight updater or gateway is never authorization for a fresh bootstrap.
- Publish assets/tag before advancing the signed stable feed. If a genuine check should display *up to date*, the authenticated feed must serve and verify A; if unavailable, say the check failed. Check in authenticated **Settings** with A: Admin can see Check, non-admin cannot access the operation, A cannot install itself. Do not click a real B update here.

## Publish B and hand off the click

- Exact feature tests: integrity check, encrypted manual backup, verified restore to a separate target, including wrong key, corrupt/truncated backup, no overwrite and sufficient bounded storage; record what was synthetic vs live. When Telegram backup is enabled, require exact account and destination, mount-bounded staging, reviewed authorization, and successful restore before enabling scheduling.
- Review the public repository diff: no machine details, data, access tokens, keys, private handoff instructions, or production receipts. Commit, push and tag the reviewed sources. Read back the exact signed B release asset, ARM64 ELF size/hash and captured source commit. Publish the signed stable feed pointer last; verify public readback, expiration and highest known sequence. A GitHub Latest tag, a git push or an upload alone does not mean the update is available.
- Verify admin Check now shows B/2.0.1 with truthful notes. **Leave Apply to the administrator.** During the requested update, capture the real version, restore/evidence proof and final public readiness. After an ambiguous Telegram write, hold behind maintenance and recover forward from that clone instead of going back to potentially stale data. Do not chain further automatic updates.

This procedure never powers off or restarts the VPS.
