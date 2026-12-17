# VitaCore Knowledge Base Operations Reference

## Compact vs Full Catalog

- **Compact catalog** (default on `/mcp` and `pavo mcp-stdio`): call `kb_search` and `kb_get_record` directly; route other operations through `vitacore_read`, `vitacore_write`, or `vitacore_manage` with `{"action": "<op>", "params": {...}}`.
- **Full catalog** (`/mcp?profile=full`, `/mcp/legacy`, `pavo mcp-stdio --profile full`): call the underlying `kb_*` tools directly using the same `params` object.

## Route Map

| Route | Actions |
| --- | --- |
| Direct | `kb_search`, `kb_get_record` |
| `vitacore_read` | `kb_list_categories`, `kb_record_history`, `kb_link_graph`, `kb_list_proposals`, `kb_export_bundle` |
| `vitacore_write` | `kb_create_record`, `kb_update_record`, `kb_append_entry` |
| `vitacore_manage` | `kb_manage_links`, `kb_delete_record`, `kb_restore_record`, `kb_rollback_record` |

## Example Grouped Update

```json
{
  "action": "kb_update_record",
  "params": {
    "record_code": "TECH-0001",
    "expected_version": 3,
    "summary": "Updated summary preserving verified evidence.",
    "change_note": "Clarify verification criteria"
  }
}
```

## Pagination and Degradation

- Browse without `query` to list records in a category (`category_slug`, not the record code prefix).
- When paging a search result, keep the original query and `search_mode_used`. If search degraded mid-pagination, restart from offset `0`.

## Receipt States to Report Accurately

- `pending_review`: staged as a proposal waiting for human review (not yet live).
- `blocked_by_tombstone`: rejected because a forget tombstone matches the content.
- `candidate`: staged due to an exclusive conflict.
- `queued_async`: enqueued for background processing (not immediately searchable).
