package codegraph

import (
	"archive/tar"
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

// Index is a local operator action. No repository, ref resolution or executable
// path is accepted by the server-side read API.
func (s SQLite) Index(ctx context.Context, repo, project, ref, binary string, rebuild bool) (Result, error) {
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
	existing := false
	if !rebuild {
		if old, err := s.Query(ctx, q); err == nil {
			if old.Snapshot.Commit == sha {
				old.State = "unchanged"
				return old, nil
			}
			existing = true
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
	hashes, err := export(ctx, repo, sha, root)
	if err != nil {
		return Result{}, err
	}
	tmpDB := filepath.Join(root, ".spannercg", "spannercg.db")
	build := func(incremental bool) (Result, error) {
		args := []string{"index", "--no-store-source", "--quiet"}
		if incremental {
			if err := os.Mkdir(filepath.Dir(tmpDB), 0700); err != nil {
				return Result{}, err
			}
			if err := copyDatabase(dst, tmpDB); err != nil {
				return Result{}, err
			}
			args = []string{"sync", "--no-store-source"}
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = root
		// Do not inherit Google credentials, Spanner bindings, Pavo keys,
		// user configuration or NODE_OPTIONS from the operator.
		cmd.Env = []string{"HOME=" + stage, "XDG_CONFIG_HOME=" + stage, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + stage, "CI=true"}
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return Result{}, fmt.Errorf("SpannerCG %s: %w", args[0], err)
		}
		meta := Snapshot{Project: project, Ref: ref, Commit: sha, Engine: Version, BuiltAt: time.Now().UTC().Format(time.RFC3339Nano)}
		return runSQLite(ctx, tmpDB, map[string]any{"seal": meta, "hashes": hashes})
	}
	result, err := build(existing)
	if existing && err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "incremental graph rejected (%v), retrying full build\n", err)
		if err = os.RemoveAll(filepath.Dir(tmpDB)); err != nil {
			return Result{}, err
		}
		result, err = build(false)
	}
	if err != nil {
		return Result{}, err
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

func copyDatabase(src, dst string) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return errors.Join(err, w.Close())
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
func export(ctx context.Context, repo, sha, root string) (map[string]string, error) {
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
		if h.Typeflag != tar.TypeReg || !source(h.Name) {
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
		_, err = io.Copy(io.MultiWriter(f, hash), tr)
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		hashes[h.Name] = fmt.Sprintf("%x", hash.Sum(nil))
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
