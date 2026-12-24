package codexcapture

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

// CaptureMeta asks the server to enforce automated capture policy in addition
// to ordinary MCP authorization. A server unaware of this key cannot opt in.
const CaptureMeta = "io.vitacore/codex-capture"

var errCancelled = errors.New("capture cancelled by server policy")

// Remote is used by one hook invocation. Never look up a key or an endpoint
// from the working directory, the user's prompt, or a stored queue item.
type Remote struct {
	ChatRoot    string
	ProjectRoot string
	CaptureAll  bool
	endpoint    string
	key         string
	session     *mcp.ClientSession
}

func LoadRemote(path string) (*Remote, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("remote config requires an absolute path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return nil, errors.New("expected private remote config file (chmod 600)")
	}
	var cfg struct {
		Endpoint    string `json:"endpoint"`
		DeviceKey   string `json:"device_key"`
		ChatRoot    string `json:"chat_root"`
		ProjectRoot string `json:"project_root"`
		CaptureAll  bool   `json:"capture_all,omitempty"`
	}
	dec := json.NewDecoder(io.LimitReader(f, 16385))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF ||
		cfg.DeviceKey == "" || strings.ContainsAny(cfg.DeviceKey, " \t\r\n") {
		return nil, errors.New("invalid remote capture config or missing device key")
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "/mcp" ||
		u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("expected an HTTPS /mcp endpoint without credentials or parameters")
	}
	if cfg.ChatRoot == "" && cfg.ProjectRoot == "" {
		return nil, errors.New("opt in with chat_root or project_root")
	}
	for _, root := range []string{cfg.ChatRoot, cfg.ProjectRoot} {
		if root != "" && (!filepath.IsAbs(root) || filepath.Clean(root) == "/") {
			return nil, errors.New("expected an absolute capture root below /")
		}
	}
	return &Remote{ChatRoot: cfg.ChatRoot, ProjectRoot: cfg.ProjectRoot, CaptureAll: cfg.CaptureAll, endpoint: cfg.Endpoint, key: cfg.DeviceKey}, nil
}

func (r *Remote) QueueName(root string) string {
	// Switching accounts or targets must never forward old conversations.
	return fmt.Sprintf("remote-%x", sha256.Sum256([]byte(root+"\x00"+r.endpoint+"\x00"+r.key)))
}

type deviceTransport struct{ key string }

func (t deviceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.key)
	return http.DefaultTransport.RoundTrip(clone)
}

func (r *Remote) Close() {
	if r.session != nil {
		r.session.Close()
	}
}

func (r *Remote) call(ctx context.Context, scope, name string, args any) (*mcp.CallToolResult, error) {
	if r.session == nil {
		client := mcp.NewClient(&mcp.Implementation{Name: "pavo-codex-hook", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: r.endpoint, DisableStandaloneSSE: true, MaxRetries: -1,
			HTTPClient: &http.Client{
				Timeout: 5 * time.Second, Transport: deviceTransport{r.key},
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
		}, nil)
		if err != nil {
			return nil, errors.New("remote MCP connection failed")
		}
		r.session = session
	}
	res, err := r.session.CallTool(ctx, &mcp.CallToolParams{
		Name: name, Arguments: args, Meta: mcp.Meta{CaptureMeta: scope},
	})
	if err != nil || res == nil || res.IsError {
		return nil, errors.New("remote MCP call failed")
	}
	return res, nil
}

func (r *Remote) Allowed(ctx context.Context, scope string) (bool, error) {
	res, err := r.call(ctx, scope, "bootstrap_session", map[string]bool{
		"include_memory": false, "include_shell": false, "has_work_tools": scope == "work",
	})
	if err != nil {
		return false, err
	}
	allowed, ok := res.Meta[CaptureMeta].(bool)
	if !ok {
		return false, errors.New("server did not confirm capture policy")
	}
	return allowed, nil
}

func (r *Remote) Bind(ctx context.Context, store *Store) {
	scope := "personal_life"
	if store.Project {
		scope = "work"
	}
	store.Allow = func() (bool, error) { return r.Allowed(ctx, scope) }
	store.Send = func(ctx context.Context, p Pair) (int, error) {
		res, err := r.call(ctx, scope, "commit_memory", map[string]any{
			"session_id": p.Session, "channel": "codex", "scope_domain": scope, "has_work_tools": store.Project,
			"turns": []map[string]string{{"role": "user", "content": p.Prompt}, {"role": "assistant", "content": p.Answer}},
		})
		if err != nil {
			return 0, err
		}
		if res.Meta[CaptureMeta] == false {
			return 0, errCancelled
		}
		raw, err := json.Marshal(res.StructuredContent)
		receipt := core.CommitMemoryResult{TurnsIngested: -1}
		if err != nil || json.Unmarshal(raw, &receipt) != nil ||
			receipt.TrustTier != string(core.TrustAssistantDerived) || receipt.SessionID != p.Session ||
			receipt.ScopeDomain != scope || receipt.TurnsIngested < 0 || receipt.TurnsIngested > 2 ||
			receipt.QueuedAsync != (receipt.TurnsIngested > 0) {
			return 0, errors.New("invalid remote capture receipt")
		}
		return receipt.TurnsIngested, nil
	}
}
