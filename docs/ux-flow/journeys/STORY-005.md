# STORY-005 — First-run setup end to end

**Ideal path:** fixed by product; the wizard's own rail claims 6 steps.
Evidence: `STORY-005-screens/01-setup-entry.png`, `01-wizard-current.png`; `useSetupWizard.ts`, `TelegramSetupWizard.vue`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | Rail says 6: API › TELEGRAM › LOG › BOTS › ACCOUNT › FINISH. Actual transitions include sub-steps for login (login-method → phone/qr → otp → 2FA), so a phone login is ~8 screens, a QR login ~5. | measured |
| Decisions | Login method (Phone vs QR) — a real, meaningful choice. Everything else is data entry. | measured |
| Re-entry | API ID / API Hash must be pasted from my.telegram.org — unavoidable, but no inline "where do I get this" affordance seen. | suspected |
| Confirmations | Final "restart" step; previously a dead end on Windows (fixed this session). | measured |
| Dead ends | **The Finish step used to spin forever on Windows** because self-restart called `os.Exit(0)`. Fixed in this session by spawning a detached replacement process. | measured |
| Hesitations | Step-rail order ambiguity (below). | measured |

## Take-away Pass

- The rail is a fixed 6-dot indicator. It cannot show the variable login sub-steps, so progress and step count disagree during login.
- **Order mismatch (defect):** the rail renders `LOG` (index 2) before `BOTS` (index 3), but the wizard transitions `authorized → bot-tokens` (line 226) and only then `→ log-group` (line 236). The user does Bots first while the rail highlights LOG first.
- Long forms (API config, bot tokens) are single screens; acceptable for a one-time setup.

**One primary action?** Yes — each step has a single Continue/Finish. Good.

## The Simpler Version
1. API credentials.
2. Login (method → code/QR → optional 2FA).
3. Bots.
4. Log group.
5. Admin account.
6. Finish.

Only two changes needed:
- Swap the rail labels/indexes so **BOTS precedes LOG**, matching the real transition order.
- After Finish, show a success screen with "Open Drive" rather than relying on the restart spinner — even with the restart fixed, the spinner gives no confirmation that setup succeeded.

## Clarity Issues
- Rail and flow disagree on LOG vs BOTS ordering (see above).
- "Finish" is the rail's last dot but is also a button label; the button that actually restarts the server is not obviously "the last thing".

Verdict: **convoluted** (not for length — for the rail contradicting the flow, and the previous hard dead end).
