# Authenticated host payload for forward bootstrap

`release-v2-ci.sh` builds the stock ARM64 supervisor and app from the same reviewed source. It adds the supervisor and three reviewed unit files in the non-loadable ELF section `.drivecloud.host.v1` *before* calculating the final ELF byte count and SHA-256. The signed manifest therefore covers all host package bytes; GitHub Release still contains only the approved runtime and its envelope. Do not add an unsigned sidecar or a third Release asset. Never overwrite the original signed 2.0.0 artifact.

## Operator extraction

1. Use the existing trusted release verifier and pinned public key to check the actual envelope, repository, stable channel, sequence, software version, commit, expiry, architecture, digest and byte count. Do not derive the expected digest by hashing whatever was downloaded. Stop if the envelope/policy is not accepted.
2. Use an **independently trusted** build of `./cmd/drivecloud-hostpack` from reviewed source; do not execute the downloaded runtime to extract anything. As an unprivileged user in an operator-controlled private directory, run:
   ```
   drivecloud-hostpack extract VERIFIED_ELF SIGNED_SHA256 SIGNED_LENGTH SIGNED_VERSION SIGNED_COMMIT NEW_PRIVATE_DIR
   ```
3. Require exit zero. It checks the outer bytes, bounded local section, fixed member names, inner SHA-256 and lengths, signed commit/version and both Go Linux/ARM64 executable identities. It prints the four extracted digests. It creates only a fresh directory; output files default to non-executable mode 0600 on POSIX. Never use a partial extraction. No unit is activated, renamed, or installed by this tool.
4. The distinct host installer is responsible for exact destination allowlists, root ownership, service quiescence, same-generation evidence, rollback boundaries, after-install digests and the original runtime/route/ledger gates. Authenticated package bytes are not proof of successful or safe deployment.

## Fixed file inventory

- `drivecloud-update-supervisor`: built from `./cmd/drivecloud-update-supervisor`.
- `drivecloud-bootstrap-auth.socket`: exact committed unit file.
- `drivecloud-bootstrap-auth.service`: exact committed unit file.
- `drivecloud-update-forward.service`: exact committed unit file; a live unit name/location is a separate installer decision.

The package carries the build version and commit, not its future release sequence; the signed outer manifest and verifier supply the sequence. Source for any existing host artifact outside this list is not authenticated by this package and must have separate verified provenance. There are no credentials or mutable host configuration values in these package inputs.
