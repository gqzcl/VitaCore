# Import ChatGPT or Claude archives into VitaCore

Extract `conversations.json` from your ChatGPT or Claude data export into a private directory. Run a preview first. Python 3 is the only dependency for parsing and previewing the archive.

```sh
python3 integrations/cold-sync/import_export.py --input "$HOME/Downloads/conversations.json" --dry-run
```

The default mode is also `dry-run`. The preview reports conversation and message counts without printing the archive text or contacting `pavo`. The importer walks the active ChatGPT branch from the root to `current_node` and reads Claude's `chat_messages` in export order. It keeps non-empty user and assistant text and strips `<vitacore_ephemeral>` blocks before counting. `--source auto` detects both formats. Use `--source chatgpt` or `--source claude` to choose explicitly, and `--limit 5` to inspect or process the first five conversations.

When ready, choose the scope and one write mode explicitly. The examples start with a single conversation. Remove `--limit 1` to import the entire archive.

```sh
python3 integrations/cold-sync/import_export.py \
  --input "$HOME/Downloads/conversations.json" --scope general --limit 1 \
  --mode cli --pavo-bin "${PAVO_BIN:-./bin/pavo}"
```

```sh
python3 integrations/cold-sync/import_export.py \
  --input "$HOME/Downloads/conversations.json" --scope general --limit 1 \
  --mode http --endpoint http://127.0.0.1:8080/internal/ingest
```

CLI mode requires `pavo ingest --stdin`. HTTP mode requires `pavo serve` with `/internal/ingest` enabled and reads the bearer token from the exported `PAVO_MEMORY_API_KEY` environment variable when set. In either mode, each conversation is one batch. The source is recorded in the channel and prefixes the session ID. If a submission fails, the importer reports its conversation number and how many earlier submissions succeeded. Counts describe submitted messages. Check VitaCore for the actual stored records after deduplication and asynchronous processing.

## iOS Shortcuts or webhook

Use **Get Contents of URL** with method **POST** and request body **JSON**. Set the fields shown below, using a UUID for `session_id` and reusing it for messages that belong to the same session. Put the key in a private `Authorization` header. For an iPhone, use a private Tailscale address or an access-controlled private tunnel URL that the phone can reach.

```sh
curl --fail --silent --show-error --max-time 10 \
  -H 'Content-Type: application/json' \
  -H "Authorization: Bearer ${PAVO_MEMORY_API_KEY:?set the ingest key in your private environment}" \
  --data-binary @- \
  "${PAVO_INGEST_URL:-http://127.0.0.1:8080/internal/ingest}" <<'JSON'
{
  "session_id": "shortcuts-example",
  "scope_domain": "general",
  "channel": "ios-shortcuts",
  "user_text": "A note to remember."
}
JSON
```

Keep `/internal/ingest` private. Never put API keys in chat prompts, webhook URLs, shared shortcuts, or committed `.env` files.
