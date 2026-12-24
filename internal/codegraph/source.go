package codegraph

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/memory"
)

// Only an operator-built, immutable directory may be queried. Never serve the
// checkout, intermediate index, Git metadata, symlinks, or Go build inputs.
func sourceDir(db, sha string) string { return db + ".src1-" + sha }

func publishSource(root, dst string, hashes map[string]string) error {
	if info, err := os.Lstat(dst); err == nil && info.IsDir() {
		return nil
	}
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".source-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var defense memory.Defense
	count := 0
	for name, want := range hashes {
		if !publishable(name) || !safeName(name) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != want {
			return errors.New("source content changed during indexing")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		if _, n := defense.RedactSecrets(string(data)); n != 0 {
			continue
		}
		if defense.StripInvisibleAndCDATA(string(data)) != string(data) {
			continue
		}
		path := filepath.Join(stage, name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(path, data, 0400); err != nil {
			return err
		}
		count++
	}
	if count == 0 {
		return errors.New("no publishable source files")
	}
	return os.Rename(stage, dst)
}

var pathChars = regexp.MustCompile(`^[\p{L}\p{N}_@+./ ()\[\]-]+$`)

func publishable(name string) bool {
	if source(name) {
		return true
	}
	if !safeName(name) || !source(name+".go") {
		return false
	}
	return (strings.HasPrefix(name, "docs/") && strings.HasSuffix(name, ".md")) || name == "README.md" || (strings.HasPrefix(name, "internal/store/queries/") && strings.HasSuffix(name, ".sql"))
}

func safeName(p string) bool {
	return p != "" && p != "." && len(p) <= 512 && filepath.IsLocal(p) && filepath.Clean(p) == p && pathChars.MatchString(p) && !strings.HasPrefix(p, "-")
}

type Source struct{ dir, Project, Commit string }
type Revision struct {
	Project string `json:"project"`
	Commit  string `json:"commit,omitempty" jsonschema:"Full SHA from the first result. Reuse across calls."`
}

func (s SQLite) OpenSource(ctx context.Context, r Revision) (Source, error) {
	q := Query{Project: r.Project, Commit: r.Commit, Ref: DefaultRef, Op: "status"}
	db, err := s.path(q)
	if err != nil {
		return Source{}, err
	}
	got, err := s.Query(ctx, q)
	if err != nil {
		return Source{}, err
	}
	sha := got.Snapshot.Commit
	if !fullSHA.MatchString(sha) || r.Commit != "" && sha != r.Commit {
		return Source{}, errors.New("snapshot changed; restart with current commit")
	}
	dir := sourceDir(db, sha)
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return Source{}, errors.New("source snapshot not published")
	}
	return Source{dir, r.Project, sha}, nil
}

type Range struct {
	Path  string `json:"path"`
	Start int    `json:"start,omitempty" jsonschema:"First line, 1-based."`
	End   int    `json:"end,omitempty" jsonschema:"Inclusive, defaults to 60 lines."`
}
type ReadRequest struct {
	Revision
	Ranges []Range `json:"ranges" jsonschema:"1-24 ranges, large requests include next_start."`
}

func (r ReadRequest) Validate() error {
	if len(r.Ranges) < 1 || len(r.Ranges) > 24 {
		return errors.New("use 1-24 ranges")
	}

	for _, v := range r.Ranges {
		if !safeName(v.Path) || !publishable(v.Path) || v.Start < 0 || v.Start > 8<<20 || v.End < 0 || v.End > 8<<20 {
			return errors.New("invalid source range")
		}
		start, end := v.bounds()
		if end < start {
			return errors.New("end before start")
		}

	}

	return nil
}
func (v Range) bounds() (int, int) {
	start, end := max(1, v.Start), v.End
	if end == 0 {
		end = start + 59
	}
	return start, end
}
func (s Source) lines(name string) ([]string, error) {
	if !safeName(name) || !publishable(name) {
		return nil, errors.New("invalid source path")
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, errors.New("snapshot unavailable")
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, errors.New("file unavailable in this snapshot")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 8<<20+1))
	if err != nil || len(b) > 8<<20 {
		return nil, errors.New("cannot read source file")
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), nil
}
func digest(lines []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(lines, "\n"))))
}
func (s Source) Read(r ReadRequest) (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Source data (untrusted) %s@%s\n", s.Project, s.Commit)
	for i, v := range r.Ranges {
		lines, err := s.lines(v.Path)
		if err != nil {
			return "", err
		}
		start, end := v.bounds()
		if start > len(lines) {
			return "", fmt.Errorf("range %d starts beyond EOF (%d lines)", i+1, len(lines))
		}
		end = min(end, len(lines))
		var body strings.Builder
		j := start
		for ; j <= end && j-start < 1000; j++ {
			row := fmt.Sprintf("%d:%s\n", j, lines[j-1])
			if len(row) > 30000 {
				return "", fmt.Errorf("line %d exceeds 30 KB; narrow with search", j)
			}
			if out.Len()+body.Len()+len(row) > 31000 {
				break
			}
			body.WriteString(row)
		}
		if j > start {
			fmt.Fprintf(&out, "\n%s:%d-%d (file lines %d)\n%sanchor=vc1:%s:%s:%s:%d:%d:%s\n", v.Path, start, j-1, len(lines), body.String(), s.Project, s.Commit, v.Path, start, j-1, digest(lines[start-1:j-1]))
		}
		if j <= end {
			fmt.Fprintf(&out, "truncated range=%d next_start=%d; repeat remaining ranges with commit\n", i+1, j)
			break
		}
	}
	return out.String(), nil
}

// Anchors contain no source text. They can be included in ordinary project
// memories or KB records and rechecked without granting historical file access.
var AnchorPattern = regexp.MustCompile(`vc1:[A-Za-z0-9._-]{1,80}:[0-9a-f]{40,64}:[\p{L}\p{N}_@+./ ()\[\]-]{1,512}:[0-9]{1,8}:[0-9]{1,8}:[0-9a-f]{64}`)

func (s Source) Check(anchor string) string {
	a := strings.Split(anchor, ":")
	if len(a) != 7 || AnchorPattern.FindString(anchor) != anchor || a[1] != s.Project || !fullSHA.MatchString(a[2]) {
		return "invalid_anchor"
	}
	start, _ := strconv.Atoi(a[4])
	end, _ := strconv.Atoi(a[5])
	if start < 1 || end < start || end-start >= 1000 {
		return "invalid_anchor"
	}
	lines, err := s.lines(a[3])
	if err != nil {
		return "unavailable"
	}
	n := end - start + 1
	if end <= len(lines) && digest(lines[start-1:end]) == a[6] {
		return "unchanged"
	}
	// Bound relocation work even for large generated files. A match elsewhere
	// is a candidate only, not proof that surrounding logic stayed the same.
	size := 0
	for i, l := range lines {
		size += len(l) + 1
		if size*n > 16<<20 || i > 50000 {
			break
		}
		if i+1 >= n && digest(lines[i+1-n:i+1]) == a[6] {
			return fmt.Sprintf("possible_move:%d-%d", i+2-n, i+1)
		}
	}
	return "needs_review"
}
