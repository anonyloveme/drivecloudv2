# Offline stable-release signing and initialization

This is a proposed operator tool, not a production key or permission to publish.
Release trees must include the exact reviewed verifier and release preparer. Do not
ship the signer or its storage on the VPS. Do not execute key enrollment as part
of a build, test, web request, or CI job. No production key has been generated
by implementing this tool.

**Identity.** The legacy internal version (e.g. v3.8.0-v2) is not a trusted
installed V2 release. The genesis artifact is product drivecloud-v2, repository
anonyloveme/drivecloudv2, channel stable, arm64, version 2.0.0 sequence 1.
The first real user-applied release B is e.g. version 2.0.1 sequence 2 and
contains the reviewed Database and Backup changes. Only same-schema releases
are supported here. The admin scans Settings; no automatic B apply in verification.

## Pre-signing review (mandatory)

* Verify the approved clean source commit, artifact generation/provenance, complete legacy/V2 UI resources, runtime/staging tests and absence of credentials. A manifest's commit field alone is not build provenance.
* Determine whether an authorized existing offline release signer already exists. Do not create a competing trust root. Confirm release key custody, protected durable storage and recovery with the operator, independently of GitHub or a downloaded release.
* Build the signer for Windows from reviewed source; use a trusted, controlled
  release account with a local NTFS profile (not a synced directory). Build and
  verify in an isolated workspace. Key material must never enter the build or the
  repo. This tool has no network or publication path. This does not make an
  online workstation air-gapped: disconnect/isolate before real signing per operator policy.
* For first enrollment ONLY when approved, run the signer with `enroll-new-key`.
  It creates one new directory under the current user's Known Folder LocalAppData.
  An existing vault makes enrollment fail closed. A partial failure must be
  inspected, NOT removed/overwritten by retry automation. It prints only the
  standard-base64 Ed25519 public key and its SHA-256 fingerprint (of the raw
  32 public bytes). `public` returns the same information. Compare the
  fingerprint through an independent trusted channel before VPS enrollment.
* The directory and files require a protected owner-only DACL and exact owner.
  The signer verifies a fixed directly mapped local NTFS volume, including
  the actual opened root filesystem and ACL/reparse/hardlink support; network
  drives, SUBST aliases, other filesystems and reparse-point ancestors are
  refused before vault creation.
  Seed is generated with standard cryptographic random, persisted only in
  CurrentUser DPAPI-protected form, fixed repo/channel-specific entropy; private
  material is used in-process and cleared best-effort. Reparse ancestry, hardlinks
  to signer files, concurrent signing and weakened ACLs fail closed. This does
  not protect against compromise of the Windows account/host, administrators or
  rollback of the entire owner-controlled vault. No export/raw key/passphrase API.

## Bootstrap A (only once)

1. Build the exact raw ARM64 ELF called `drivecloud-v2-linux-arm64`. Inspect build metadata,
   expected size/digest and test receipts separately. Stage a fresh output directory.
   Use `drivecloud-release-prepare prepare-bootstrap SCHEMA SPEC RAW_ELF NEWDIR`.
   This requires the same live schema, pinned product/repo/channel/arch and
   seq1/2.0.0, admits no migration, and produces manifest.json plus domain-separated
   signing-input.bin, not an unsigned policy. Independently review the canonical
   manifest digest, notes, commit, expiration and exact asset digest. Do not take
   the expected digest or public key on trust from the same unauthenticated feed.
   Operator preflight: all manifest/signature/bundle inputs and outputs must be
   in a controlled owner-only local NTFS staging directory, not inside the key
   vault, not shared, synchronized, substituted, or reached through a junction,
   reparse point, short-name alias or hardlink. The CLI's public-file pathname
   checks are not an atomic hostile-directory traversal defence. Inspect real
   paths and ACLs before signing; deny other local accounts write access.
2. Sign the canonical manifest file, not an arbitrary payload or a hash:
   `drivecloud-release-signer sign EXPECTED_PUBLIC_FINGERPRINT APPROVED_MANIFEST_SHA256 MANIFEST NEW_RAW_SIG`.
   Signer validates exact canonical schema, scope and sequence, signs
   `updater.SigningMessage(manifest)`, records a private append-only receipt and
   flushes before returning the raw detached signature in a NEW file. Identical
   latest proposal can be re-exported, not replaced. A partial/malformed receipt
   stops all further signing until operator-led review. No secrets printed.
3. `drivecloud-release-prepare seal-bootstrap PINNED_PUBLIC_KEY_B64 MANIFEST RAW_SIG RAW_ELF NEW_ENVELOPE`.
   Signature, exact ELF, canonical manifest and sequence are independently checked.
   Bootstrap is an out-of-band one-time installation: verify/enroll the *actual*
   installed binary digest, manifest digest, commit, schema, arch and version,
   with the independently received key, using reviewed root-owned supervisor
   context and health/restore gates. The in-memory verification policy here is
   not enrollment authority or proof A is installed; a separate installer/receipt
   must bind A. Never invent a sequence 0, trust the public key in a release, or
   relabel a former installed binary as signed A.

## B and later

* Prepare B with the **ordinary** `prepare POLICY SPEC RAW_ELF NEWDIR` using a
  verified installed policy and expected schema. Sign with the same operator
  command, seal with the ordinary `seal POLICY MANIFEST RAW_SIG RAW_ELF NEW_ENVELOPE`.
* Before signing compare authoritative public highest sequence/revision, deployed
  baseline and local signer receipts. Never restore stale state and re-sign a
  used sequence. The offline tool can't see a forked public feed or missing
  suffix if a user restores a whole stale vault **or deletes the last receipt(s)**.
  Compare the highest independently durable signed manifest sequence/version,
  digest and public key against the published protected feed revision, immutable
  tags/artifacts, deployed high-water floor and local receipts before each sign.
  Keep the highest approved sequence/digest separately in a trusted record
  (including signed but unpublished proposals). For any lost/uncertain receipt,
  suffix deletion, restored vault or disagreement: STOP. Verify history separately;
  do not silently generate a replacement key.
* Publish to immutable tag drivecloud-v2-<sequence>-<version> pointing to the
  exact approved commit; never use v* or old upstream jobs. Verify tag commit,
  uploaded raw ELF length/digest and envelope readback first. Last, publish the
  signed envelope to protected drivecloud-v2-stable/update-envelope.json and
  verify the exact feed revision. Scanning GitHub Latest is not the protocol.
  Manifest validity max 7 days. Publish B with adequate time for the user's
  first click; don't renew an envelope at the same version/sequence. A fresh
  version/sequence needs new review, usable minimum_sequence for intended clients
  and rebuilt assets; no lowering installed antirollback floor.
* Keep immutable signed manifest/public release evidence separately. Do not
  automatically reset/revoke trust on expiry or signer failure. Key loss, suspected
  compromise or Windows reprovision requires a separately approved *out-of-band*
  recovery/rotation: stop publication, pin newest verified history, enroll new
  public trust after authenticating both operator and host, preserve the highest signed/public/deployed rollback
  floor, rehearse on a clone before re-enabling. DPAPI files alone are not
  portable recovery; use authorized tested recovery of the Windows user/profile
  and DPAPI material, or a reviewed offline hardware signer/custody design.
  Never commit private material or its DPAPI backup to GitHub.
