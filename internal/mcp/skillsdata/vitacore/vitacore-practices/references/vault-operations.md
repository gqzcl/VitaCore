# Private Vault requests

Use the named `vault_request` tool when available. In the compact catalog, use `vitacore_write` even for `list` and `status`. A request to add an entry from a session with work tools looks like this.

```json
{"action":"vault_request","params":{"operation":"add","has_work_tools":true}}
```

Never send usernames, passwords, API keys, tokens, private keys or recovery material in tool arguments, guide drafts, chat, memory or archives. The user enters credentials in their own browser.

## Check availability

- In incognito, stop. All Vault operations are unavailable.
- In a session with work tools, pass `has_work_tools:true`. Work isolation permits only `add`, including when enforced by the server. Stop after delivering the link. Even `status` is unavailable.
- If initialization is required, direct the user to initialize the Vault privately in the VitaCore admin console. If unavailable, report the limitation without asking for secrets.

## Choose one operation

| User wants to | `operation` | Additional fields and outcome |
| --- | --- | --- |
| Add a credential | `add` | No extra fields. Returns a link to enter it privately. |
| Find an existing entry | `list` | No extra fields. Only opt-in public aliases are visible. An empty list says nothing about private entries. |
| Open an entry privately | `open` | Pass an exact shared `alias` from `list`. The user can view it in their browser. |
| Test a GitHub token | `github` | Pass an exact shared `alias` from `list`. With approval, the browser sends the token to `https://api.github.com/user`. Only the result returns. |
| Check a previous request | `status` | Pass the returned `ticket` alone. Never create another link just to check progress. |

If no shared alias matches, stop. The owner can opt in to sharing a non-sensitive label in Vault settings.

For `add`, `open` or `github`, send the exact returned `url` privately to the owner. Never open, inspect, automate or fill the page for them. Keep the ticket and link out of persistent notes.

A ticket lasts ten minutes and can be claimed once. Both `pending` and `claimed` are unfinished. Only `completed` confirms the requested operation. Report `failed`, `expired` or `denied` as returned. Stop on denial.
