# Required no-key GitHub-native dispatcher rehearsal

**Not active workflows. Complete only on separately owner-approved disposable
public GitHub repository/control branch, never with the real signing key,
release assets, live data, or VPS.** The repository's plan/ownership should
match the production personal public repository. No actual configuration,
dispatch, deployment review or secret enrollment is authorized merely by
these instructions.

Official GitHub documentation confirms the built-in job token is a
repository-scoped GitHub App installation token, and workflow_dispatch is an
exception to the normal recursion block:
https://docs.github.com/en/actions/concepts/security/github_token .
The workflow-dispatch REST endpoint requires Actions:write and the
2026-03-10 version specifies a workflow run ID response:
https://docs.github.com/en/rest/actions/workflows#create-a-workflow-dispatch-event .
The documentation does not explicitly guarantee the precise child actor or
environment self-review behavior of this chain. Confirm it on actual GitHub
before any production signing secret. Do not assume.

## Setup and proof of approval boundary

1. Owner separately approves a disposable public probe repository with
   reviewed branch name drivecloud-release-control-probe and fixed inert probe
   workflows below. Register workflow_dispatch on the default branch too
   (inert registration only), protect the selected probe control ref, and
   set environment drivecloud-native-dispatch-probe to exactly that branch,
   required reviewer the owner only, Prevent self-review ON, administrator
   bypass OFF, no secrets. No other environments or privileges. Record
   actual authoritative environment data and branch policy (including exact
   reviewer ID).
2. Owner directly dispatches probe-child on probe ref with probe_case=direct.
   It reaches the environment waiting state. Verify in own GitHub session
   that owner cannot approve their own initiating run. Inspect run actor and
   triggering_actor, exact ref, run attempt 1, environment ID and review
   policy. Cancel that no-op run; no marker should execute.
3. Owner dispatches probe-dispatch on the same protected probe ref, using
   built-in GITHUB_TOKEN only, Actions:write and contents:read. It requests a
   NEW probe-child workflow_dispatch with fixed ref and probe_case=bot.
   The returned run ID must be exactly read back; actor and triggering_actor
   must both be github-actions[bot], type Bot, same ID distinct from owner;
   run attempt 1, head/ref exact, event workflow_dispatch.
4. While child waits, dispatcher token's pending_deployments result must
   contain exactly probe environment with current_user_can_approve=false
   and sole owner reviewer. Agent cannot approve: the documented approval
   endpoint requires Deployments:write, intentionally absent from dispatcher
   token. If owner separately authorizes a negative POST attempt, test only
   this no-key disposable run, expect denial, and stop immediately if it
   unexpectedly advances. Do not grant dispatcher Deployments:write. Owner
   opens exact child run in personal GitHub session, checks current_user_can_approve
   true and owner is reviewer, approves with comment APPROVE_SYNTHETIC_ONLY,
   and verifies child marker was emitted only after approval. Independently
   read /actions/runs/RUN_ID/approvals and bind exact owner ID, environment ID,
   comment, time/run ID. See
   https://docs.github.com/en/rest/actions/workflow-runs#get-pending-deployments-for-a-workflow-run ,
   https://docs.github.com/en/rest/actions/workflow-runs#review-pending-deployments-for-a-workflow-run ,
   https://docs.github.com/en/rest/actions/workflow-runs#get-the-review-history-for-a-workflow-run .
5. Missing/ambiguous HTTP response (including 204 instead of expected run
   ID), unexpected actor, unavailable permissions, owner unable to approve,
   or branch/approval policy mismatch means STOP. Do not re-dispatch blindly,
   approve an ambiguous run, enroll a real key, or turn off prevent-self-review.
   Read actual state, then present the owner a separately approved dedicated
   dispatcher identity or explicit self-review decision. GitHub App OIDC
   workload federation is currently org-owned private app preview, not
   assumed available for a personal repo:
   https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/workload-federation-in-github-apps .
   A separate narrowly scoped installation app/collaborator needs separate
   owner approval, credentials and actual successful rehearsal.

## Probe templates (copy only into the approved disposable probe repo)

Replace `PROBE_OWNER/PROBE_REPO` with the exact approved new disposable
repository, not anonyloveme/drivecloudv2. Install/record reviewed source bytes
and control ref before use; direct and bot tests deliberately have no signing
or publication capability.

```yaml
# .github/workflows/probe-child.yml
name: approval probe only
on:
  workflow_dispatch:
    inputs:
      probe_case:
        required: true
        type: choice
        options: [direct, bot]
permissions:
  contents: read
  actions: read
jobs:
  probe:
    if: github.repository == 'PROBE_OWNER/PROBE_REPO' && github.ref == 'refs/heads/drivecloud-release-control-probe'
    environment: drivecloud-native-dispatch-probe
    runs-on: ubuntu-24.04
    steps:
      - name: No-op marker
        run: |
          printf 'APPROVED_SYNTHETIC_ONLY actor=%s run=%s attempt=%s\n' "$GITHUB_ACTOR" "$GITHUB_RUN_ID" "$GITHUB_RUN_ATTEMPT"
```

```yaml
# .github/workflows/probe-dispatch.yml
name: dispatch probe only
on: workflow_dispatch
permissions:
  contents: read
  actions: write
jobs:
  probe:
    if: github.repository == 'PROBE_OWNER/PROBE_REPO' && github.ref == 'refs/heads/drivecloud-release-control-probe' && github.run_attempt == '1'
    runs-on: ubuntu-24.04
    steps:
      - name: Request exact no-op child
        env:
          GH_TOKEN: ${{ github.token }}
        shell: bash
        run: |
          set -euo pipefail
          test "$GITHUB_REPOSITORY" = PROBE_OWNER/PROBE_REPO
          run=$(gh api --method POST -H 'X-GitHub-Api-Version: 2026-03-10' "repos/$GITHUB_REPOSITORY/actions/workflows/probe-child.yml/dispatches" -f ref=drivecloud-release-control-probe -f 'inputs[probe_case]=bot' --jq .workflow_run_id)
          [[ "$run" =~ ^[1-9][0-9]*$ ]]
          # Actual GitHub response, not an assumed actor. Do not POST approval.
          gh api "repos/$GITHUB_REPOSITORY/actions/runs/$run" --jq '{id,event,head_branch,head_sha,run_attempt,actor:{login:.actor.login,id:.actor.id,type:.actor.type},triggering_actor:{login:.triggering_actor.login,id:.triggering_actor.id,type:.triggering_actor.type}}'
          # Waiting is asynchronous. Poll read-only until pending or bounded timeout.
          for attempt in $(seq 1 30); do
            result=$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$run/pending_deployments")
            if jq -e 'length == 1 and .[0].environment.name=="drivecloud-native-dispatch-probe" and .[0].current_user_can_approve==false and (.[0].reviewers|length)==1' <<<"$result" >/dev/null; then
              jq '[.[]|{environment:{id:.environment.id,name:.environment.name},current_user_can_approve,reviewers:[.reviewers[]|{type,login:.reviewer.login,id:.reviewer.id}]}]' <<<"$result"
              exit 0
            fi
            sleep 5
          done
          exit 1
```

Production workflow uses the same token type, only named sign/publish child
on exact trusted control ref and approved reservation/predecessor/ELF SHA.
Bot identity alone is not cryptographic parent-workflow lineage. Other bot
dispatch attempts never authorize release: exact protected reservation,
current policy, actual owner approval and immutable verification remain
required. Retry only a fresh reviewed dispatcher run (never re-run child job).
After exact real probe evidence, root and reviewer check it and authorize
the first actual key creation separately. First website Update Apply remains
the user's action.
