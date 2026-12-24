package codegraph

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type BuildOptions struct {
	PublishSource bool
	WithContext   bool
	SpannerCG     string
	SCIPGo        string
	Rebuild       bool
}

// Index is a local operator action. No repository, ref resolution or executable
// path is accepted by the server-side read API.
func (s SQLite) Index(ctx context.Context, repo, project, ref string, opts BuildOptions) (Result, error) {
	if ref == "" {
		ref = DefaultRef
	}
	q := Query{Project: project, Ref: ref, Op: "status"}
	dst, err := s.path(q)
	if err != nil {
		return Result{}, err
	}
	if err = os.MkdirAll(s.Dir, 0700); err != nil {
		return Result{}, err
	}
	lock := dst + ".lock"
	if err = os.Mkdir(lock, 0700); err != nil {
		return Result{}, fmt.Errorf("acquire index lock: %w", err)
	}
	defer os.Remove(lock)
	head := func() (string, error) {
		b, err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
		sha := strings.TrimSpace(string(b))
		if err != nil {
			return "", fmt.Errorf("resolve %s with git: %w", ref, err)
		}
		if !fullSHA.MatchString(sha) {
			return "", fmt.Errorf("cannot resolve %s in repository", ref)
		}
		return sha, nil
	}
	sha, err := head()
	if err != nil {
		return Result{}, err
	}
	if !opts.Rebuild {
		if old, err := s.Query(ctx, q); err == nil && old.Snapshot.Commit == sha && old.Snapshot.WithContext == opts.WithContext && (opts.SCIPGo == "" || old.Snapshot.GoDirect) {
			if opts.PublishSource {
				if err = s.publish(ctx, repo, dst, sha); err != nil {
					return Result{}, err
				}
			}
			old.State = "unchanged"
			return old, nil
		}
	}
	stage, err := os.MkdirTemp(s.Dir, ".build-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(stage)
	root := filepath.Join(stage, "src")
	if err = os.Mkdir(root, 0700); err != nil {
		return Result{}, err
	}
	var defs []indexedDefinition
	var sites []callSite
	var collect func(string, []byte)
	if opts.WithContext || opts.SCIPGo != "" {
		collect = func(path string, data []byte) {
			if opts.WithContext {
				defs = append(defs, goDefinitions(path, data)...)
			}
			if opts.SCIPGo != "" {
				sites = append(sites, goCallSites(path, data)...)
			}
		}
	}
	hashes, err := export(ctx, repo, sha, root, opts.SCIPGo != "", collect)
	if err != nil {
		return Result{}, err
	}
	tmpDB := filepath.Join(root, ".spannercg", "spannercg.db")
	// In 0.1.19 sync can resolve the same symbol differently depending on
	// the previous graph. Build from scratch so results depend only on this tree.
	args := []string{"index", "--no-store-source", "--quiet"}
	env := []string{"HOME=" + stage, "XDG_CONFIG_HOME=" + stage, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + stage, "CI=true"}
	if opts.SCIPGo != "" {
		overlay := filepath.Join(stage, "index.scip")
		if err := indexGo(ctx, root, sha, opts.SCIPGo, overlay, env); err != nil {
			return Result{}, err
		}
		args = append(args, "--scip", overlay)
	}
	cmd := exec.CommandContext(ctx, opts.SpannerCG, args...)
	cmd.Dir = root
	// Keep credentials, machine Spanner bindings and NODE_OPTIONS out.
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return Result{}, fmt.Errorf("SpannerCG index: %w", err)
	}
	meta := Snapshot{WithContext: opts.WithContext, Project: project, Ref: ref, Commit: sha, Engine: Version, BuiltAt: time.Now().UTC().Format(time.RFC3339Nano)}
	result, err := runSQLite(ctx, tmpDB, map[string]any{"seal": meta, "definitions": defs, "sites": sites, "hashes": hashes, "requireSCIP": opts.SCIPGo != ""})
	if err != nil {
		return Result{}, err
	}
	if opts.PublishSource {
		if err = s.publish(ctx, repo, dst, sha); err != nil {
			return Result{}, err
		}
	}
	if now, err := head(); err != nil || now != sha {
		return Result{}, errors.New("ref changed during build, retry index")
	}
	if err = os.Chmod(tmpDB, 0600); err != nil {
		return Result{}, err
	}
	if err = os.Rename(tmpDB, dst); err != nil {
		return Result{}, err
	}
	return result, nil
}

func source(path string) bool {
	if !filepath.IsLocal(path) || strings.ContainsAny(path, "\\\r\n") {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
		switch part {
		case "persona-repo", "secrets", "credentials", "node_modules", "vendor", "dist", "build", "coverage", "__pycache__":
			return false
		}
	}
	switch filepath.Ext(path) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".cjs", ".mjs", ".py", ".rs", ".java":
		return true
	}
	return false
}

// Work from a clean, immutable export. Never follow symlinks or copy repository
// config into the indexer. Require a matching file digest for every input.
func export(ctx context.Context, repo, sha, root string, withGoModule bool, collect func(string, []byte)) (map[string]string, error) {
	return exportFiltered(ctx, repo, sha, root, withGoModule, collect, source)
}
func (s SQLite) publish(ctx context.Context, repo, db, sha string) error {
	dst := sourceDir(db, sha)
	if info, err := os.Lstat(dst); err == nil && info.IsDir() {
		return nil
	}
	root, err := os.MkdirTemp(s.Dir, ".export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	hashes, err := exportFiltered(ctx, repo, sha, root, false, nil, publishable)
	if err != nil {
		return err
	}
	return publishSource(root, dst, hashes)
}
func exportFiltered(ctx context.Context, repo, sha, root string, withGoModule bool, collect func(string, []byte), include func(string) bool) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "archive", "--format=tar", sha)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	tr := tar.NewReader(pipe)
	hashes := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		moduleFile := withGoModule && (h.Name == "go.mod" || h.Name == "go.sum")
		if h.Typeflag != tar.TypeReg || (!moduleFile && !include(h.Name)) {
			continue
		}
		if h.Size > 8<<20 {
			return nil, fmt.Errorf("source file exceeds 8 MiB: %s", h.Name)
		}
		path := filepath.Join(root, h.Name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		var buf bytes.Buffer
		dst := io.MultiWriter(f, hash)
		capture := collect != nil && filepath.Ext(h.Name) == ".go"
		if capture {
			dst = io.MultiWriter(dst, &buf)
		}
		_, err = io.Copy(dst, tr)
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		if capture {
			collect(h.Name, buf.Bytes())
		}
		if !moduleFile {
			hashes[h.Name] = fmt.Sprintf("%x", hash.Sum(nil))
		}
	}
	if _, err = io.Copy(io.Discard, pipe); err != nil {
		return nil, err
	}
	if err = cmd.Wait(); err != nil {
		return nil, err
	}
	if len(hashes) == 0 {
		return nil, errors.New("no supported source files")
	}
	return hashes, nil
}

// indexGo runs only on an operator-selected, trusted Go module. Resolve the
// machine's existing caches before switching to the empty build HOME.
func indexGo(ctx context.Context, root, sha, bin, output string, env []string) error {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return errors.New("--scip-go needs a root go.mod")
	}
	settings := exec.CommandContext(ctx, "go", "env", "GOMODCACHE", "GOCACHE")
	settings.Dir = root
	settings.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=")
	raw, err := settings.Output()
	if err != nil {
		return fmt.Errorf("read Go cache locations: %w", err)
	}
	paths := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(paths) != 2 || !filepath.IsAbs(paths[0]) || !filepath.IsAbs(paths[1]) {
		return errors.New("invalid Go cache locations")
	}
	cmd := exec.CommandContext(ctx, bin, "index", "--module-version", sha, "--repository-remote", "local.invalid/snapshot", "--output", output)
	cmd.Dir = root
	cmd.Env = append(env, "GOMODCACHE="+paths[0], "GOCACHE="+paths[1], "GOPROXY=off", "GOSUMDB=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOENV=off", "GOFLAGS=-mod=readonly", "GOMAXPROCS=3", "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("scip-go index (check Go version and offline dependencies): %w", err)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
