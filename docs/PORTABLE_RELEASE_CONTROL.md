# Portable DriveCloud V2 stable release control (proposal; activation separately approved)

This standard lets the owner or any authorized developer/AI work from any
computer. No particular PC/model, private signing file, Telegram session, VPS
password, or live data is required for a source build. GitHub hosts the build and
approval; the website still checks the existing Ed25519 signed stable feed and
**only the admin performs the first real Update click**. A source push, a signed
Release, feed publication, and the actual deployed release are distinct.

## 1. Fixed identities and setup before any real key

- Repository `anonyloveme/drivecloudv2`, public. Application source branch
  `master`, exact reviewed runtime commit. Release machinery resides on a
  separately protected `drivecloud-release-control` ref; its commit is NOT the
  runtime version stamp. The four new workflows dispatch only from that ref.
  The candidate workflow checks out the selected 40-hex runtime commit and
  proves it belongs to master. Publication never uses old main/v* workflow.
- The owner explicitly selected `master` as the default branch; the old
  `main` branch is retired. GitHub dispatch requires workflow registration on
  the default branch. Keep ONLY the inert files under the existing directory
  `docs/default-main-workflow-registration/` (historical path name) at matching
  workflow filenames on master. They intentionally cannot build, sign or
  publish. The executable versions are on the protected control branch; select
  that branch in Actions UI or via
  `gh workflow run ... --ref drivecloud-release-control`.
  Do not recreate main, activate the legacy main/v* release path, push a v* tag,
  or inadvertently publish anything. Verify default branch and the exact
  inert and executable workflow contents before dispatch.
- Before key creation, the owner separately configures:
  1. Rulesets/branch protection: master changes by reviewed PR; no force push
     or delete; trusted control ref only owner-reviewed changes, block direct
     agent updates, no force push/delete, require status checks and independent
     release-control code review for modifications. Protect the stable feed
     branch name even before it exists. Protect product tags
     `drivecloud-v2-*` from alteration or deletion. Enable GitHub immutable
     Releases before creating the first Release. Do not use a generic bypass
     for all Actions/admin/AI tokens simply to make publication pass.
  2. Environments `drivecloud-stable-signing` and
     `drivecloud-stable-publish`, selected deployment branch exactly
     `drivecloud-release-control` (branch, not tag or wildcard), required
     reviewer owner `anonyloveme`, administrator bypass disabled,
     Prevent self-review ON. Use the trusted native dispatcher with built-in
     GITHUB_TOKEN (Actions:write only plus contents:read) to create an exact
     bot-initiated child run. Actual child actor and distinct personal owner
     review must first be proven in the no-key disposable rehearsal
     [NATIVE_DISPATCH_REHEARSAL.md](NATIVE_DISPATCH_REHEARSAL.md).
     If it fails, STOP; do not disable self-review. A separate dispatcher
     identity or owner-approved self-review fallback requires a separate
     decision/review. Never allow
     an AI agent to approve its own release or possess the owner's approval
     credentials. An owner/admin who can change protections remains a trust
     boundary, not a capability an environment can remove.
  3. Default Actions token read-only; no write permission for candidate or
     signer, no untrusted PR/fork trigger, no pull_request_target,
     workflow_run, arbitrary workflow URL, self-hosted production runner, or
     cached/remote executable in the key-bearing job. Restrict release-control
     workflow changes and third-party actions; use the pinned full SHA
     references in these reviewed files. Review old release workflows and
     repo-level secrets separately (no legacy secrets in the new pipeline).
  4. Rehearse the candidate/dispatch/sign/publish flows using isolated synthetic fixture authority and
     inert/no production-secret configuration first; prove unauthorized refs,
     omitted approval, wrong key, duplicate sequence, stale approval, wrong
     asset, expiry, failed read-back and protected-feed conflicts fail closed.
     Local unit/mock tests alone are not a real Actions/environment rehearsal.
  5. Read-only verify no current production signer/vault/trust pin exists and
     no signed history/Stable feed exists, including independent VPS installed
     identity; don't create a competing trust root. If trust or history exists,
     stop and recover it instead of creating a new key.

GitHub public standard hosted runners and environment required-reviewer rules
are available without an additional paid runner plan
([billing](https://docs.github.com/en/actions/concepts/billing-and-usage),
[environment setup](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/manage-environments),
[rulesets](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository),
[immutable Releases](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)).
No paid provider is required. Verify actual permissions/settings and runner
availability before activating; plan limits/security features can change.

## 2. First key enrollment: owner-controlled, one time only

Owner has selected protected GitHub Actions. This is intentionally different
from the prior Windows DPAPI-only proposal; no Windows key was created for that
proposal. Retain the Ed25519 raw-32 public pin and 64-byte signature protocol.
This option keeps the private seed in a GitHub **environment Actions secret**
only, NOT a repository/Agents/Dependabot secret, not on VPS, not in build
artifacts or any chat. A trusted ephemeral hosted runner sees the seed briefly
only after owner approval; this is not a hardware HSM or a defence against
compromised GitHub/owner/control code. A keyless/OIDC signature is not a
drop-in replacement for this verifier. A separately approved external KMS
supporting Ed25519 RAW could later replace custody, not the wire format.

After exact source review, actual protection verification and explicit GO,
the owner may use a verified official GitHub CLI and trusted release tool from
any controlled PC/OS. Build `cmd/drivecloud-release-enroll` with the reviewed
Go toolchain; inspect its hash and source. Run in the owner's authenticated
terminal, not a CI runner or agent-supplied secret text:

```
drivecloud-release-enroll approve-first-drivecloud-stable-key ABSOLUTE_VERIFIED_GH_PATH ABSOLUTE_NEW_PUBLIC_RECEIPT_PATH
```

The helper checks the authenticated owner ID, protected control ref, both
exact environments and sole owner reviewer, prevent-self-review/no bypass,
selected branch policy, immutable release setting using the owner read
permission, and absence of the key name/public pin.
If API settings aren't verifiable it refuses; do not weaken its checks. The
owner must also inspect the actual rulesets/default workflows and no prior
public/deployed trust. It generates a seed in process memory, writes only a
public receipt first, pipes base64 seed directly into official
`gh secret set --env drivecloud-stable-signing --app actions`, no seed in argv,
logs, files, artifacts or chat. Official CLI locally encrypts the secret
([gh secret set](https://cli.github.com/manual/gh_secret_set)). No automated
retry if uncertain: inspect exact public receipt and secret NAME only. Never
overwrite a key or reset trust. The receipt survives failure to prevent blind
replacement.

The owner compares the SHA-256 fingerprint of the raw 32-byte Ed25519 public
key independently from the local public receipt, and sets the two non-secret
repository variables `DRIVECLOUD_RELEASE_PUBLIC_B64` and
`DRIVECLOUD_RELEASE_FINGERPRINT` to those exact values. Only the same
independently approved PUBLIC key is provisioned to the root-owned VPS trust
policy during verified bootstrap A. A feed or a downloadable artifact is
never its own trust authority. GitHub secret values cannot be recovered from
GitHub: if lost/compromised, freeze publication and rotate out-of-band after
owner approval, preserve highest signed/public/deployed sequence/digests,
test new trust on a clone first. No automatic new seed or floor reset. If
portable encrypted recovery escrow is desired, design it separately; never
export a plaintext seed or publish a backup.

## 3. Repeatable ordinary release

1. From any computer, read AGENTS/HANDOFF/RELEASING; make minimal changes,
   keep V1 algorithms/data compatible, test local and isolated ARM64, push only
   reviewed source to master. Use product `2.X.Y` and increasing contiguous
   sequence. A = 2.0.0 sequence 1, B = 2.0.1 sequence 2. Do not label old
   inherited version or synthetic QA artifacts as a product Release.
2. Dispatch `drivecloud-v2-candidate.yml` from the protected control branch:
   exact runtime commit, product version, independently proven Linux legacy
   inventory SHA-256. It uses reviewed release-v2-ci.sh, pinned Go/Node,
   locked dependencies and no signing key. Record exact candidate workflow
   run ID, upload artifact ID, trusted control SHA, runtime SHA, raw ELF bytes
   and SHA-256. Native ARM64 acceptance and DB/file/worker/backup checks must
   exercise the actual candidate bytes, not just a Windows cross-build or a
   synthetic tagged build. Record the independent clean test/evidence SHA-256.
3. Prepare canonical manifest with reviewed `drivecloud-release-prepare`
   (`prepare-bootstrap` for A, `prepare` for later using validated installed
   policy), exact raw ELF SHA/size, production repo/channel/ARM64 and same schema.
   For backup-compatible releases include the previously reviewed canonical
   signed privilege/backup ABI note; no new privilege or schema without review.
   Date/expiry fixed once, max validity 7 days. The owner independently checks
   exact current public immutable tag/asset/feed and VPS/observed rollback
   floor; the signer has no knowledge of user data or VPS receipts.
4. Reserve the exact proposal before signing on the protected control ref.
   Use the reviewed helper, no secret:
   ```
   python3 scripts/release-control/make_proposal.py MANIFEST RUN_ID ARTIFACT_ID CONTROL_SHA LEGACY_INVENTORY_SHA REVIEW_RECEIPT_SHA PREVIOUS_ENVELOPE_SHA NEW_RESERVATION reserve-reviewed-candidate
   ```
   `PREVIOUS_ENVELOPE_SHA` is SHA-256 of prior signed **envelope** bytes
   independently verified, or literal `genesis` for the first ever reservation
   (this is NOT an installed seq0 policy). `NEW_RESERVATION` is
   `release-control/reservations/approved-%016d.json`, zero-pad sequence to 16
   decimal digits. Commit only reviewed canonical public reservation by
   protected owner review. Never alter or delete earlier proposals/receipts;
   only one pending proposal is allowed. Each finalized receipt in
   `release-control/receipts/approved-%016d.json` contains exact signed envelope
   bytes. Keep the latest independent sequence/digest also outside the branch.
   A compromised/restored ref could erase a suffix; compare external evidence.
5. Dispatch `drivecloud-v2-dispatch.yml` with stage=sign, exact reservation
   SHA-256, predecessor **envelope** SHA, and candidate ELF SHA. Trusted
   no-key dispatcher preflights exact candidate and requests only fixed
   sign child workflow with GITHUB_TOKEN. Verify actual bot actor and child
   attempt 1; no reruns or ambiguous dispatch retries. Public review job
   verifies control commit, approval history, previous API + public stable
   feed bytes, candidate workflow/identity and raw static ARM64/hash (rejects
   QA build tags). Owner examines preflight summary, exact source and reviewed
   test evidence; approve protected signing environment with exact comment shown in summary
   (`APPROVE <proposalSHA>`). This binds the owner decision to the exact
   proposed artifact/manifest/history. A fresh runner mechanically checks
   current environment/branch policy, run/actor/attempt and actual owner-only
   review history before the secret-bearing step. It
   repeats checks: never checkout/execute candidate with the key, only reads
   its single bounded ELF from verified artifact ZIP; same verifier, canonical
   manifest, strict public fingerprint, contiguous prior verified receipts.
   Sign step only receives environment secret; no push/deploy permission. It
   signs domain-separated raw bytes and locally verifies output. The exact
   same pending reservation may be deterministically retried; no different
   bytes at same sequence. If ambiguous or expired, STOP and reconcile;
   no refresh/re-sign same sequence with changed bytes.
6. Commit exact public signed envelope output from the run to the matching
   `receipts/approved-%016d.json` via owner-approved protected review. No
   signing secret in receipt. No publication yet.
7. Dispatch the native dispatcher with stage=publish and the same reservation,
   previous envelope and exact ELF SHA. The bot child has a secretless review
   and separate owner publication approval. Owner verifies immutable Releases
   setting via own GitHub settings/authorized read, then copies exact comment
   `IMMUTABLE_ENABLED <proposalSHA>`. Restricted job token intentionally lacks
   Administration:read for the setting endpoint; it mechanically verifies
   current environment and actual owner approval/comment instead. It
   re-verifies completed receipt and exact candidate, current tag and draft
   assets/readback. If immutable setting drifted before publishing, a mutable
   public Release may already exist: stop, report partial, keep the stable feed
   unchanged, do not overwrite/delete/re-sign same sequence. Then publishes
   exact raw ELF + signed envelope under release ID tag on runtime commit,
   confirms immutable and public readback of both assets over fixed TLS
   release URLs, and **only then** advances exact signed envelope on
   `drivecloud-v2-stable/update-envelope.json` using non-force Git reference CAS.
   It reads back API and public feed. No automatic overwrite of existing draft
   or tag, no forced ref, no arbitrary URL, no redirect outside exact CDN.
   If proper branch rules deny generic Actions token publication to the
   protected feed, STOP with exact prepared commit. Owner can approve that
   commit by protected ref/PR (initial absent branch requires first owner
   creation); verify the release and predecessor still match, then exact public
   feed readback. Do not grant a broad bypass to all workflows. A dedicated
   narrow GitHub App/short-lived publisher token restricted to protected
   publishing may be considered separately; do not add it automatically.
   If CDN readback is temporarily stale after verified ref advance, wait/read
   again; no second write or altered same-sequence manifest. Record exact feed
   revision, expiry, tag, SHA, and verified current installed floor.
8. A bootstrap installs the exact signed A runtime with reviewed independent
   public trust and data-preservation checks; do NOT relabel existing binary
   as signed A, nor install from source commit alone. Publish B only when
   deployed A verified and user has adequate time before expiry. User opens
   Settings → Check → Update (reserved first production click); future ordinary
   compatible releases repeat this flow without SSH or dependence on a PC.
   Changes requiring new privilege/schema/remote backup grant are separate
   operator review. VPS remains running; no policy change by workflow.

## 4. Authority limitations and evidence

A protected environment approval controls key access, but an attacker who can
alter the approved release-control workflow/ref or act as owner can bypass
that model. Review the exact workflow commit and immutable approvals; keep
agent credentials restricted. A signing job cannot infer true runtime safety
from SHA alone. Candidate build receipt plus native acceptance are required.
The current prototype checks public bytes, immutable history, selected artifact,
and fails closed, not a full independent TUF threshold system. GitHub API
settings/branch/runner behavior must be exercised in a disposable synthetic
environment before actual enrollment. Local synthetic and mocked tests do not
prove a live GitHub dispatch, distinct actor review, secret enrollment, or actual release.
See the mandatory [no-key GitHub probe](NATIVE_DISPATCH_REHEARSAL.md).

Never sign or upload user secrets, live database, backup data, VPS addresses,
cookies, private keys or Telegram credentials. Do not use the previous
Windows-only vault to mint a parallel key. For loss, prefix history mismatch,
uncertain sign/import/publication, authorization failure, or failed acceptance:
stop publication, preserve evidence, recover out of band with owner, use only
higher reviewed sequence/version when protocol permits. Never lower rollback
floor; do not auto-apply any newly published asset.
