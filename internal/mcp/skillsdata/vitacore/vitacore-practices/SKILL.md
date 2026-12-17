---
name: vitacore-practices
description: Manage VitaCore habits, evidence-backed practice trials, and safe browser-encrypted Vault requests over MCP without exposing credentials or mutating L0 persona.
metadata:
  category: practices-and-vault
  provider: vitacore
---

# VitaCore Habits, Practice Trials, and Vault Workflow

Use this workflow to inspect or tune curated habits, run time-boxed habit trials backed by real observations, or initiate secure Vault links when credentials are involved.

## 1. Curated Habits (`set_practice`)

1. Inspect current habit revisions via `vitacore_read({"action": "memory_briefing", "params": {}})`.
2. Use `expected_revision: 0` if unset, or the current `revision` returned by `memory_briefing`.
3. Validate with `vitacore_guide`, then apply via `vitacore_write({"action": "set_practice", "params": {"habit": "...", "intensity": "...", "expected_revision": 0}})`:
   - `habit`: `continuity`, `evidence`, or `curation`
   - `intensity`: `brief`, `guided`, or `off`
4. On revision conflict, re-read `memory_briefing` before deciding whether to retry.

## 2. Time-Boxed Habit Trials (`practice_trial`)

1. Check `practice_trials` in `memory_briefing` first (at most 2 active/review/kept trials per `scope_domain`).
2. Start a trial (`1` to `30` days) with `operation: "start"`, `scope_domain`, `occasion` (`resume`, `decision`, `finish`, `correction`), `method` (`check_context`, `verify_result`, `seek_exception`, `review_impression`, `find_thread`), `days`, and `expected_revision`.
3. After genuinely applying the method, record an evidence node (`memory` or `lesson` in the same domain, eligible for explicit mention) and submit `operation: "observe"` with `result` (`helpful`, `mixed`, `unhelpful`) and `evidence_id`. Never log synthetic observations.
4. When a trial expires to `review`, check outcomes and counterexamples, then call `keep` (requires at least one still-visible `helpful` observation in the current round), `adjust`, or `drop`.

## 3. Vault Requests (`vault_request`)

Whenever a user needs to store, view, or verify a secret/credential:

1. Never ask the user to paste passwords, API keys, tokens, or private keys into chat, memory, or KB archives.
2. Call `vitacore_write({"action": "vault_request", "params": {"operation": "add"}})` (or `list`, `open`, `github`, `status` as needed).
3. Hand the returned private URL verbatim to the user. Never open, inspect, automate, or submit the Vault page on the user's behalf.

For the full Vault operation table and isolation rules, read `references/vault-operations.md`.
