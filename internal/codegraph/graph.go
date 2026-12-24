// Package codegraph publishes rebuildable, commit-scoped code graphs.
// Only the local CLI has a writer. MCP receives a read-only Reader.
package codegraph

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const DefaultRef = "refs/heads/main"
const Version = "0.1.19"

var (
	projectID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)
	refName   = regexp.MustCompile(`^refs/(heads|remotes)/[a-zA-Z0-9][a-zA-Z0-9_./-]{0,180}$`)
	fullSHA   = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

type Query struct {
	NoContext bool   `json:"no_context,omitempty" jsonschema:"Omit optional definition snippets."`
	Project   string `json:"project" jsonschema:"Registered project ID."`
	Ref       string `json:"ref,omitempty" jsonschema:"Full Git ref. Default refs/heads/main."`
	Op        string `json:"op" jsonschema:"status, search, callers, callees or impact."`
	Symbol    string `json:"symbol,omitempty" jsonschema:"Substring for search, exact name or qualified name (Go Type.Method or Type::Method) for edges."`
	File      string `json:"file,omitempty" jsonschema:"Exact repo-relative file for disambiguation."`
	Commit    string `json:"commit,omitempty" jsonschema:"Expected full Git SHA. Mismatches suppress graph results."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum matches, 1-50 (default 12)."`
}

func (q Query) Validate() error {
	if !projectID.MatchString(q.Project) {
		return errors.New("invalid project ID")
	}
	if q.Ref != "" && (!refName.MatchString(q.Ref) || strings.Contains(q.Ref, "..") || strings.Contains(q.Ref, "//") || strings.HasSuffix(q.Ref, "/")) {
		return errors.New("invalid ref, use refs/heads/... or refs/remotes/...")
	}
	if q.Commit != "" && !fullSHA.MatchString(q.Commit) {
		return errors.New("commit must be a full lowercase SHA")
	}
	if q.Limit < 0 || q.Limit > 50 || len(q.File) > 512 || len(q.Symbol) > 256 {
		return errors.New("limit, file or symbol out of bounds")
	}
	switch q.Op {
	case "status":
		if q.Symbol != "" || q.File != "" {
			return errors.New("status takes no symbol or file")
		}
	case "search", "callers", "callees", "impact":
		if strings.TrimSpace(q.Symbol) == "" {
			return errors.New("symbol is required")
		}
	default:
		return errors.New("unknown code graph op")
	}
	return nil
}

type Snapshot struct {
	WithContext bool   `json:"with_context,omitempty"`
	SCIPFiles   int    `json:"scip_files,omitempty"`
	Project     string `json:"project"`
	Ref         string `json:"ref"`
	Commit      string `json:"commit"`
	Engine      string `json:"engine"`
	BuiltAt     string `json:"built_at"`
	Files       int    `json:"files"`
	Nodes       int    `json:"nodes"`
	Edges       int    `json:"edges"`
}

type Match struct {
	Name      string `json:"name"`
	Qualified string `json:"qualified"`
	Kind      string `json:"kind"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Depth     int    `json:"depth,omitempty"`
}

type Result struct {
	Definitions []Definition `json:"definitions,omitempty"`
	Snapshot    Snapshot     `json:"snapshot"`
	State       string       `json:"state"`
	Matches     []Match      `json:"matches,omitempty"`
	Truncated   bool         `json:"truncated,omitempty"`
}

type Reader interface {
	Query(context.Context, Query) (Result, error)
}

type SQLite struct {
	Dir    string
	Tenant string
}

func (s SQLite) path(q Query) (string, error) {
	if s.Dir == "" {
		return "", errors.New("code graph disabled: set PAVO_CODEGRAPH_DIR")
	}
	if !filepath.IsAbs(s.Dir) {
		return "", errors.New("PAVO_CODEGRAPH_DIR must be absolute")
	}
	if err := q.Validate(); err != nil {
		return "", err
	}
	// No path component comes directly from the protocol.
	id := sha256.Sum256([]byte(s.Tenant + "\x00" + q.Project + "\x00" + q.Ref))
	return filepath.Join(s.Dir, fmt.Sprintf("%x.db", id)), nil
}

//go:embed sqlite.cjs
var bridge string

// Use the same Node runtime as the indexer, without a resident daemon, cgo
// or an additional database driver in the core binary.
func runSQLite(ctx context.Context, path string, request any) (Result, error) {
	var result Result
	data, err := json.Marshal(request)
	if err != nil {
		return result, err
	}
	cmd := exec.CommandContext(ctx, "node", "--no-warnings", "-e", bridge, path)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return result, fmt.Errorf("SQLite graph: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return result, err
	}
	err = json.Unmarshal(out, &result)
	return result, err
}

// Bound parallel Node processes independently of the memory service.
var readSlots = make(chan struct{}, 3)

func (s SQLite) Query(ctx context.Context, q Query) (Result, error) {
	if q.Ref == "" {
		q.Ref = DefaultRef
	}
	file, err := s.path(q)
	if err != nil {
		return Result{}, err
	}
	if _, err = os.Stat(file); os.IsNotExist(err) {
		return Result{}, errors.New("no published graph for project and ref")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case readSlots <- struct{}{}:
		defer func() { <-readSlots }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	r, err := runSQLite(ctx, file, q)
	if err != nil {
		return Result{}, errors.New("graph unavailable: check Node.js and rebuild index")
	}
	if r.Snapshot.Project != q.Project || r.Snapshot.Ref != q.Ref || r.Snapshot.Engine != Version {
		return Result{}, errors.New("incompatible snapshot: rebuild index")
	}
	return r, nil
}
