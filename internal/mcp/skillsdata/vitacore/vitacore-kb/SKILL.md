---
name: vitacore-kb
description: Search, read, author, update, link, and roll back VitaCore Knowledge Base dossiers over MCP using kb_search, kb_get_record, vitacore_guide preflight checks, and optimistic version concurrency.
metadata:
  category: knowledge-base
  provider: vitacore
---

# VitaCore Knowledge Base Workflow

Use this workflow for standalone reference documents, project dossiers, SOPs, and technical notes stored in VitaCore's Knowledge Base (`kb_*`).

## 1. Search and Read Before Writing

1. Search existing dossiers with `kb_search({"query": "...", "limit": 5})`.
2. Read the full dossier (body, `current_version`, metadata, timeline, and links) with `kb_get_record({"record_code": "TECH-0001"})`.
3. If you do not know the target `category_slug`, required `metadata` fields (`field_schema`), or review policy, inspect categories via `vitacore_read({"action": "kb_list_categories", "params": {}})`.
4. Consolidate by topic instead of creating duplicate records for the same subject.

## 2. Preflight with `vitacore_guide`

Before writing in the default compact catalog:

1. Call `vitacore_guide({"action": "kb_update_record"})` (or `kb_create_record` / `kb_append_entry`) to inspect the exact schema and example.
2. Optionally pass `params` to `vitacore_guide` to validate structure without writing to the database.
3. Never place secrets or credentials into guide drafts or archive content.

## 3. Choose the Right Write Operation

- **`kb_update_record`**: Update an existing dossier when current understanding changes. Always pass `expected_version` copied from `kb_get_record`. Remember `body_markdown` replaces the full body; preserve dates, evidence, uncertainty, and verification status. On version conflict, re-read and merge instead of bumping the version blindly.
- **`kb_append_entry`**: Append a dated milestone or development entry without rewriting the whole body.
- **`kb_create_record`**: Create a new dossier only for a distinct topic; supply `category_slug`, `title`, and self-contained `body_markdown`.

## 4. Manage Links, History, and Rollback

- Inspect version history with `kb_record_history` (`vitacore_read`) before rolling back.
- Manage dossier links (`kb_manage_links`), trash (`kb_delete_record`), restore (`kb_restore_record`), or version rollback (`kb_rollback_record`) via `vitacore_manage` (or directly in full catalog) only when requested.

For exact grouped call envelopes, pagination rules, and receipt states, read `references/operations.md`.
