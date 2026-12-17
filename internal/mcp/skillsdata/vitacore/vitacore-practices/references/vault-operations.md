# VitaCore Vault MCP Operations Reference

Route through `vitacore_write({"action": "vault_request", "params": {...}})` in compact catalog, or call `vault_request` directly in full catalog.

| `operation` | Required / Optional Params | Behavior |
| --- | --- | --- |
| `list` | none | Lists only aliases the user explicitly marked as shared. |
| `add` | none | Returns a one-time private link (10-minute TTL) for the user to unlock Vault and add an entry in their own browser. |
| `open` | `alias` | Returns a private link for the user to approve and view the shared alias in their own browser. |
| `github` | `alias` | Returns a private link where the user's browser verifies the named GitHub token directly against `https://api.github.com/user` and reports only pass/fail. |
| `status` | `ticket` | Checks ticket status: `pending`, `claimed`, `completed`, `failed`, `denied`, or `expired`. |

## Isolation and Security Boundaries

- In work-isolated mode (`has_work_tools: true`, `work_*`, or `PAVO_FORCE_WORK_MODE=true`), only `add` is allowed.
- In `incognito` mode, Vault requests are disabled.
- The model never receives plaintext secrets; tickets expire after 10 minutes and can be claimed at most once.
