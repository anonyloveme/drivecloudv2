# Verified authenticated Apply and qualified-backup carry (not provisioned)

The current gateway proxies loopback HTTP, strips forwarded headers, and sets
X-Forwarded-Proto=https for app compatibility. That is **not** evidence of TLS on
the browser ingress, and a same-Origin/CSRF header or anonymous external HTTPS
probe cannot prove an authenticated admin used that ingress. No existing bridge
supplies such evidence. The receipt patch does not claim otherwise.

## Fail-closed policy

Production admission config must explicitly implement RequireApplyRoute from
the actual root-protected, independently validated backup qualification and
authorization state for the installed identity and target. Unknown or corrupt
state is an error. Never-qualified ordinary updates can proceed as before, with
no ApplyReceipt. If a previously qualified automatic carry requires authenticated
Apply, missing verifier/ticket/proof refuses the operation before accepting any
job or beginning maintenance. It must not be allowed to update and later hold
the live application merely because proof was absent.

VerifyApplyRoute is intentionally optional and nil pending the independently
provisioned trusted ingress below. IngressTicket is an opaque private bridge
field, NOT an accepted browser parameter, URL, cookie, or HTTP header. The
existing app must not populate it from arbitrary client headers. No credentials,
anonymous probe, synthetic verifier, fixture boolean, or guessed Cloudflare
configuration can substitute for the actual route proof.

## One-time setup prerequisite, retaining the existing public DNS/Tunnel

Select a reviewed and tested authenticated ingress arrangement:

1. Independently inspect the exact existing Tunnel/hostname ownership and
   effective Cloudflare edge route/policy, including verified public certificate,
   HTTPS-only handling for this hostname, no alternate untrusted ingress to this
   admin route, and authoritative edge TLS-visitor scheme semantics (rather
   than trusting an arbitrary inbound header). Pin the protected tunnel/hostname,
   connector installation identity, route/edge policy generation, and trust
   provenance. Keep fresh independent control-plane evidence; if it cannot be
   verified, do not enable qualified carry. Don't expose account tokens or
   change DNS/Tunnel without separately authorized deployment.
2. Make the connector-to-gateway transport an exclusive authenticated path:
   a dedicated private Unix socket with correct ACL and per-connection
   SO_PEERCRED plus exact enrolled cloudflared service/process generation,
   executable/config/cgroup/start identity, or equivalent independently
   enrolled mTLS origin transport with a pinned client identity. Do not assume
   that localhost TCP means cloudflared. If cloudflared transport support is
   unavailable, use a separately reviewed local authenticated transport; keep
   the public hostname and tunnel. Ensure untrusted app/worker processes cannot
   access or impersonate the issuer. A direct TLS endpoint may instead attest
   a genuine negotiated TLS connection on an enrolled dedicated ingress.
3. Gateway trusts edge-generated visitor HTTPS information only on that
   verified authenticated connector transport and pinned verified edge policy.
   Require the exact canonical host, POST /api/update/apply (actual route verified
   against app registration), HTTPS origin, ordinary CSRF conditions, no query,
   correct live generation/gate epoch. Strip any client-supplied internal
   attestation header, even aliases. On this single authorized path mint a
   cryptographically random handle with <=120s lifetime. Bind it to exact
   request identity, same-origin route, active generation, exact release
   selection/current release, and one-way ephemeral session-token binding.
   Read the session/selection only within the already-authorized local proxy
   request handling; do not save or leak raw cookie/password or request body
   in the handle map, logs, TLS smoke test, journal, or telemetry. Forward
   only the internally minted handle to the exact trusted app, which passes it
   as IngressTicket on the already protected admin RPC after its existing
   session+CSRF+origin checks. Disable the handle on proxied failure/deactivation.
4. The supervisor calls a private root-only authenticated gateway control
   interface to consume the handle atomically, exactly once even on invalid
   use, matching its independently hashed live session and actual old/next
   release. The verifier checks current route/connector/edge-policy generation,
   issuer instance, exact route/method/origin/fresh expiry and non-replay.
   Return the canonical pinned Origin, actual attestation type and SHA256
   of the nonsecret provenance transcript, never the handle, session binding,
   credentials or password. Gate restarts invalidate unconsumed handles.
   Negative tests: forged direct TCP/headers, wrong peer/generation, HTTP
   visitor, wrong session/host/path/method/release and expired/replayed handles
   all fail. Actual native fixture must first demonstrate the full transport,
   edge assurance and genuine authenticated browser POST, without accepting
   arbitrary synthetic booleans or exporting login secrets.
5. Admission itself independently checks admin password, session and credential
   generation, verifies the signed target, rechecks the policy and route
   before acceptance, and saves a typed, hash-bound receipt including old/next
   identity, JobID, issuance, actor/credential fingerprints, pinned origin and
   provenance digest to the immutable root job journal before any dispatch.
   Receipt is historical; it does not re-authorize Telegram sends. Subsequent
   activation still requires fresh independently validated admin/release,
   complete maintenance/drain/runtime/route and qualification checks. Carry
   can only use the exact current job receipt with fresh separate runtime,
   TLS availability and writer evidence. Optional backup sends remain behind
   explicit consent; no public probe is sent the browser cookie/password.

The optional source-only receipt boundary is testable with a synthetic
verifier, but that cannot authorize a real carry. The protected connector
binding/control-plane attestations and end-to-end ticket path remain explicit
one-time integration prerequisites. If the actual deployed route cannot
provide these, continue ordinary never-qualified updates and keep qualified
automatic carry disabled until a reviewed safe route exists.
