# Practice trials

Read the current `memory_briefing` without a time filter. Find the trial by domain, occasion and method. Use a visible `scope_domain` from the briefing. Each domain has two slots shared across `trying`, `review` and `kept` trials. Reuse a matching trial.

## Start or adjust

This `vitacore_write` example starts a one-week trial of checking actual results at the end of project tasks.

```json
{"action":"practice_trial","params":{"operation":"start","scope_domain":"project","expected_revision":0,"occasion":"finish","method":"verify_result","days":7}}
```

Pick one `occasion` from `resume`, `decision`, `finish`, `correction` and one `method` from `check_context`, `verify_result`, `seek_exception`, `review_impression`, `find_thread`. Set `days` to 1–30.

Only `start` omits `trial_id`. Every later operation needs `scope_domain`, `trial_id` and the latest `expected_revision` copied from the trial's `revision` (vN). Each write advances the revision. On conflict or uncertain delivery, reread before acting again.

## Observe during `trying`

1. Apply the method when its occasion arises. Identify an actual outcome, including mixed or negative results. Starting a trial alone provides no evidence.
2. Use a same-domain `memory` or `lesson` produced and recorded in this round. If needed, use `record_insight` with the real conditions, action, result and limits. Evidence must be active, verified or corroborated, with `disclosure_channel` set to `explicit` and `mention_policy` set to `proactive_ok`. Only use this policy when safe to mention unprompted. Skip the observation if evidence is private or missing.
3. Set `operation` to `observe`, `evidence_id` to the **Episode ID** (`episode_id`), and `result` to `helpful`, `mixed` or `unhelpful`. An Event ID or default `explicit_ask_only` memory is ineligible. Use each episode once per trial. Check the returned count and evidence IDs.

## Decide from the evidence

At expiry the trial pauses in `review`. Pass each recent evidence ID as `anchor_id` to `memory_timeline` via `vitacore_read`. Check the conditions and counterexamples.

- `keep` requires `review` and at least one still-visible helpful outcome this round. It retains the scoped trial without changing tenant-wide settings. If the evidence is withdrawn, the trial can return to review.
- `adjust` supplies a new occasion, method and duration using the same fields as start. It begins a fresh round with fresh counts.
- `drop` retires the trial. Confirm `dropped` in the receipt. Future briefings omit it.

Only `observe` takes feedback fields. Check the returned status, revision and round before reporting success.
