# Signed backup profile compatibility v1

Ordinary same-schema releases that preserve the reviewed backup capability carry exactly one signed manifest note:

`drivecloud-profile-v1:<SHA256 of drivecloud-privileges-v1.json>:<SHA256 of drivecloud-backup-abi-v1.json>`

These two files freeze the reviewed baseline contract, including source fingerprints as provenance. They are not regenerated for every compatible bug fix. A later release may reuse the digests only after independent review confirms the same privileges, storage/wire ABI, no-send continuity, and host guard. Changed privileges or an incompatible ABI require a separately authorized capability migration; do not re-label them as compatible.

The first eligible backup release requires a separately authenticated, root-owned local capability, actual bounded two-slot storage and stock preflight. Publishing a release or clicking Apply does not create Telegram send authority. Backup enrollment remains explicit; automatic backup is disabled until the actual binding, encrypted read-back/restore and owner approval gates succeed.

These public contract files contain no deployment paths, local receipt identities, user data, credentials or signing keys. They describe product policy, not evidence that any particular installation has satisfied it.
