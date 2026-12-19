# VitaCore archive operations

## Route by the advertised tools

Both catalogs expose `kb_search` and `kb_get_record` directly. For operations on one existing record, pass exactly one of `record_code` or `record_id`. Link operations use endpoint codes.

| Compact tool | Available archive actions |
| --- | --- |
| `vitacore_read` | `kb_list_categories`, `kb_record_history`, `kb_link_graph`, `kb_list_proposals`, `kb_export_bundle` |
| `vitacore_write` | `kb_create_record`, `kb_update_record`, `kb_append_entry` |
| `vitacore_manage` | `kb_manage_links`, `kb_delete_record`, `kb_restore_record`, `kb_rollback_record` |

Example after reading version 3 of a runbook and confirming a summary change. In compact mode the same object goes to `vitacore_guide` for optional input validation and to `vitacore_write` for execution. Validation leaves permissions, category policy and version checks to execution. In full mode call `kb_update_record` with only the contents of `params`.

```json
{
  "action": "kb_update_record",
  "params": {
    "record_code": "SOP-0001",
    "expected_version": 3,
    "summary": "After deployment, check both the health endpoint and a real request.",
    "change_note": "Include the application-level check."
  }
}
```

## Search and review

- Copy the category slug from `kb_list_categories`. Use its `field_schema` keys in `metadata`. For paged searches preserve filters, advance `offset` by the returned item count and copy `search_mode_used` into `search_mode`. For browse, omit both `query` and `search_mode`. If semantic search degrades midstream, restart at offset 0 with `lexical`.
- A staged receipt (`pending_review`) contains `staged_proposal_id`. Match that ID in `kb_list_proposals` by status (`pending`, `approved`, `rejected`). Only a human administrator can decide proposals. Verify the record after approval.
- After a lost response, inspect the live record, timeline and pending proposals before retrying. Repeating a create or append can duplicate material.

## Manage only the requested change

- **Links.** Inspect `kb_link_graph` with `center_code`. For `kb_manage_links`, set the inner `params.action` to `add` or `remove`, with `src_code`, `dst_code` and `relation_type`. Removing without a type deletes every relation in that direction. Verify the resulting edge. Either category can require review.
- **Prior content.** Call `kb_record_history` with `compare_from_version` and `compare_to_version` for a diff. Read old bodies with `kb_get_record` and `include_versions:true`. For rollback, pass `target_version` and a `reason` to `kb_rollback_record`. Verify a new revision with the selected content. Timeline entries and links are separate.
- **Trash.** `kb_delete_record` moves a record to trash. Check with `kb_search({"query":"SOP-0001","search_mode":"exact_code","deleted_mode":"only_deleted"})`, substituting the target code. Use `kb_restore_record` for recovery, then open the live record. Protected categories require administrator restoration. Permanent purge is admin-only.
