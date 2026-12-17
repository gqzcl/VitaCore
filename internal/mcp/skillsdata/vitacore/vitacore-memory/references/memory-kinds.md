# VitaCore Memory Kinds, Policies, and Temporal Recall

## Insight Kinds (`record_insight`)

| `kind` | Purpose | Key Fields | Notes |
| --- | --- | --- | --- |
| `memory` | Standalone durable conclusion or preference | `summary`, `scope_domain`, `mention_policy` | Do not populate graph triple fields. |
| `fact` | Evidenced subject-predicate-object triple | `summary`, `subject_entity` (`User` for owner), `predicate`, `object_value`, optional `valid_from` / `valid_to` | Exclusive conflicts stage as `candidate`; resolve state changes via `update_memory`. |
| `event` | Shared experience or milestone | `summary`, optional `occurred_at` (RFC3339, past time) | Defaults `mention_policy` to `explicit_ask_only`. |
| `lesson` | Reusable method validated in practice | `summary` (conditions, failure, remedy), optional `occurred_at` | Never self-promote a lesson into a permanent policy. |
| `impression` | Tentative observation about the owner | `summary` (basis, context, limits) | Recheck against current statements; do not write as graph facts. |

## Standard Domains and Policies

- `scope_domain` / `scopes`: `general`, `work`, `project`, `knowledge`, `personal_life`.
- `disclosure_channel`: `explicit` (may be referenced naturally) or `subconscious` (silent calibration only).
- `mention_policy`: `explicit_ask_only` (default), `proactive_ok` (safe for startup or unprompted mention), `implicit_only`, `never_cross_domain`.

## Linking Memories (`link_memory`)

Call via `vitacore_write({"action": "link_memory", "params": {"from": "<uuid>", "to": "<uuid>", "relation": "..."}})`:

- `derived_from`: conclusion -> source
- `continues`: later event -> earlier event in the same confirmed thread
- `supports` / `challenges`: observed event with actual conditions and result -> tested lesson
- `corrects`: revised lesson -> superseded lesson (verify conditions first)
- `related` / `reported_cause`: related nodes or stated causal link (never invent causation from chronology alone)

## Temporal Recall Patterns (`recall_memory`)

- Relative date queries: pass `query_timestamp` (RFC3339 with offset, e.g. `2026-12-18T09:00:00+08:00`) so words like `昨天` or `last week` resolve in the user's calendar.
- Topic + date prefix/suffix: separate with a space, such as `上周 部署` or `deploy yesterday`.
- Explicit window: `{"query": "timeline", "time_window": {"start": "...", "end": "..."}, "trace": true}` (half-open `[start, end)`).
- `trace: true` exposes per-channel retrieval ranks only for returned explicit items; subconscious items remain silent.
