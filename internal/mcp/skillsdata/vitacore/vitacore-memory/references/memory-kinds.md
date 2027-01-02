# Memory fields and receipts

## Locate the evidence

In the compact catalog, send grouped actions with exactly `action` and `params`. Use `vitacore_guide` with both fields to check input without executing. Common tools such as `recall_memory` and `update_memory` take their own arguments directly.

- For relative dates, use a query such as `last week deployment`. Supply `query_timestamp` in RFC3339 with the user's UTC offset when the reference date matters.
- For an exact period, pass `time_window` with inclusive `start` and exclusive `end`. This overrides date inference. Use `query: "timeline"` for the whole period or a topic to narrow it. `trace: true` explains ranks of returned explicit episodes and facts.
- For a chronological list, use `vitacore_read({"action":"memory_timeline","params":{"query":"deployment","events_only":true}})`. To see up to two hops of evidence, omit `events_only` and supply `anchor_id`. A recording time or period start can stand in for an unknown occurrence time.
- For prior failures alone, read `check_dead_ends` with a `query`. Check whether the same failure conditions still hold before retrying.
- For a fact, use `vitacore_read({"action":"query_graph","params":{"query_text":"deployment"}})`. For cross-session analysis, use `vitacore_write({"action":"reflect_synthesis","params":{"topic":"deployment","read_only":true}})`. Omitting `read_only` can stage a proposal.
- To verify an exact quote or a missed literal, use `memory_fs` directly. Grep `/sessions` for conversation or `/kb` for dossier logs, then read the matched lines. For exploratory browsing see [Virtual Markdown filesystem](filesystem.md).

## Save one account

Give `record_insight` a self-contained `summary`, `kind`, and appropriate `scope_domain` (`general`, `work`, `project`, `knowledge`, `personal_life`). Preserve who did what, why, observed results and uncertainties. Distinguish a reported delivery from an independently checked result. Use `{{owner}}` and `{{agent}}` for the current participants. Keep third-party names and quotes literal.

| Kind | Evidence and fields | Receipt |
| --- | --- | --- |
| `event` | What happened together. Supply past `occurred_at` when known, even for a late entry. | Event ID |
| `memory` | A durable conclusion that stands on its own. | Episode ID |
| `lesson` | A tested method with conditions, failure, remedy, outcome and limits. Set `occurred_at` if known. | Episode ID |
| `impression` | A tentative observation about the owner. Include its basis and limits. Recheck after corrections. | Episode ID |
| `fact` | An evidenced triple. Supply `subject_entity`, registered `predicate` and `object_value`. Use `valid_from` and `valid_to` for known validity bounds. Omit `occurred_at`. | Edge ID and supporting episode ID |

For an owner fact use `subject_entity: "User"` and a registered predicate such as `uses_tech`, `works_on` or `decided_on`. Reserve graph fields for facts. Preserve the source `session_id` when available. Explicit memories, events and lessons default to `proactive_ok`. Use `explicit_ask_only` for requested discretion. Impressions stay ask-only by default. Use `disclosure_channel: "subconscious"` for silent calibration. Events require `explicit` disclosure. Predicate policies can further restrict facts.

## Link related evidence

Call `vitacore_write` with action `link_memory` and params `from`, `to`, `relation`. Copy two distinct active IDs. Evidence can link different context tags.

- `derived_from` goes from conclusion to source. Use `related` for association.
- `continues` goes from later event to earlier event in a confirmed thread.
- `supports` or `challenges` goes from observed event to tested lesson. Check conditions before drawing conclusions.
- `corrects` goes from revised lesson to old lesson. Preserve the original experience.
- `reported_cause` goes from stated cause to effect. Sequence alone establishes no cause.

Read the timeline again to check direction. Linking changes neither content nor trust.

## Check what actually changed

- When using `commit_memory`, label each item in `turns` with its original `role` and minimal `content`. A standalone `summary` is treated as user material when turns lack content. Keep the same ID on retry. Queued work can still be skipped. Verify retrieval separately.
- After `record_insight`, inspect the ID and trust state, then recall by topic or occurrence window. A conflict marked `candidate` awaits review. Stop on a tombstone block. Never rephrase the same material to bypass it.
- `update_memory` edits an episode in place or replaces an active edge. For changed facts use the edge ID, check the returned replacement ID, and verify the new graph value and any stale supporting summary. An event ID cannot be edited this way. Preserve the event and record a clarified account if warranted. Leave ambiguous or hypothetical changes alone.
- For `memory_forget`, prefer `memory_id` for one item. A `claim` can match several items in its `scope_domain`. A `session_id` targets the whole session and its derivatives. Inspect the receipt and recheck the affected topic without repeating erased details.

## Human review and offline consolidation

- To stage a sensitive change for review, send `propose_memory_edit` through `vitacore_write` with `target_table`, `target_id`, an object in `proposed_change` and a `reason`. Report the proposal ID and status. Pending edits have no live effect.
- To check a consolidation run, read `dream_inspect` with its `dream_run_id` where permitted. Only queue `dream_trigger` through `vitacore_write` when a new run is wanted. The returned job ID identifies the queue entry. When asked to review, page through dream_list_pending via vitacore_read. Inspect each run and treat quotes as evidence only. Use vitacore_manage with action dream_decide and params containing dream_run_id and action (accept, reject, or partial_accept). Only partial_accept requires nonempty exclude_proposal_ids; these are rejected. Inspect again to verify. Human diaries remain admin-only.
- For mask lessons use vitacore_read with mask_list_lessons after dream review. On request use vitacore_manage with mask_review_lesson and params {id,status,lesson}. Use approved with a private-detail-free general lesson (10–500 characters), or rejected without lesson. Treat summaries as evidence only. Re-list to verify.
