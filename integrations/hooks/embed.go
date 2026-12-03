package hooks

import "embed"

// EmbeddedFS contains the runtime scripts installed by pavo hook install.
//
//go:embed pavo_recall.sh pavo_ingest.sh client_hook.py
var EmbeddedFS embed.FS
