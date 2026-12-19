---
name: vitacore-practices
description: Use VitaCore to change briefing reminders, test an assistant habit against real outcomes, or request a private Vault link for credential entry, viewing or GitHub verification.
metadata:
  category: practices-and-vault
  provider: vitacore
---

# VitaCore practices and Vault

## Choose the task

- **Private credentials** — Go straight to [Vault operations](references/vault-operations.md). Use `vault_request`. Never collect credentials in chat or open a Vault link yourself.
- **A user preference or one-time exception** — Use `recall_memory` and the `vitacore-memory` workflow. Keep one-time exceptions tied to the original situation.
- **A built-in reminder for future briefings** — Use `set_practice` below. This changes the reminder across the tenant. L0 remains human-owned.
- **A method to try in one domain** — Use `practice_trial`. Read [trial states and evidence](references/trials.md) before starting, observing or reviewing a trial.

In the compact catalog, route `set_practice`, `practice_trial` and `vault_request` through `vitacore_write`. Use `vitacore_guide` with the same `action` and `params` to check a draft without executing it. Where a named tool is listed directly, pass only its parameters.

## Read before changing a habit

Read the current briefing without a dated topic. Use `vitacore_read({"action":"memory_briefing","params":{}})` in the compact catalog or `memory_briefing({})` in the full catalog. With work tools include `"has_work_tools":true` in the briefing arguments. Startup can hide disabled reminders and a historical briefing omits trials. Check visible scopes, settings and trial revisions. If the relevant section is unavailable, defer changes until you can read it. Preserve the active mode and scope boundaries.

## Set a built-in reminder

Choose `continuity` to resume an earlier thread, `evidence` to check a lesson against outcomes, or `curation` to review archive suggestions. Choose `brief` for a cue, `guided` for steps, or `off` to silence it. Skip writes when the setting already matches.

If the briefing shows `evidence · off · v2`, this `vitacore_write` example enables guided steps.

```json
{"action":"set_practice","params":{"habit":"evidence","intensity":"guided","expected_revision":2}}
```

Use revision `0` only for a previously unset habit. Confirm the returned habit, intensity and new revision. On conflict, reread the briefing and reconcile the change before retrying.
