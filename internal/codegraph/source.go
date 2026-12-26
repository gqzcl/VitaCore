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
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/memory"
)

// Version the publication format independently of the graph. Even an
// unchanged commit must not reuse a snapshot built with the old filters.
func sourceDir(db, sha string) string { return db + ".src2-" + sha }

const sourceBytes = 8 << 20
const metadataPrefix = "\x00metadata-only "

func (s SQLite) publish(ctx context.Context, repo, db, sha string) error {
	dst := sourceDir(db, sha)
	if info, err := os.Lstat(dst); err == nil && info.IsDir() {
		return nil
	}
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".source-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	count := 0
	err = walkArchive(ctx, repo, sha, func(h *tar.Header, input io.Reader) error {
		if !safeName(h.Name) || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeSymlink) {
			return nil
		}
		data, err := snapshotData(h, input)
		if err != nil {
			return err
		}
		path := filepath.Join(stage, h.Name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		count++
		return errors.Join(err, f.Close())
	})
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("no publishable source files")
	}
	return os.Rename(stage, dst)
}

// Metadata stubs contain no original bytes or symlink targets. The leading NUL
// distinguishes them from all published text, including user-authored comments.
func snapshotData(h *tar.Header, input io.Reader) ([]byte, error) {
	meta := func(kind string, size int64) ([]byte, error) {
		return []byte(fmt.Sprintf("%skind=%s bytes=%d", metadataPrefix, kind, size)), nil
	}
	if h.Typeflag == tar.TypeSymlink {
		return meta("symlink", int64(len(h.Linkname)))
	}
	if protectedFile(h.Name) {
		return meta("protected", h.Size)
	}
	if h.Size > sourceBytes {
		return meta("oversize", h.Size)
	}
	b, err := io.ReadAll(io.LimitReader(input, sourceBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != h.Size {
		return nil, io.ErrUnexpectedEOF
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return meta("binary", h.Size)
	}
	text := memory.Defense{}.RedactSourceSecrets(string(b))
	var out strings.Builder
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || unicode.Is(unicode.Cf, r) || r >= 0xe0000 && r <= 0xe007f {
			fmt.Fprintf(&out, "\\u{%04X}", r)
		} else {
			out.WriteRune(r)
		}
		if out.Len() > sourceBytes {
			return meta("oversize", h.Size)
		}
	}
	text = strings.ReplaceAll(out.String(), "<![CDATA[", `\u003C![CDATA[`)
	text = strings.ReplaceAll(text, "]]>", `]]\u003E`)
	if len(text) > sourceBytes {
		return meta("oversize", h.Size)
	}
	return []byte(text), nil
}

func protectedFile(name string) bool {
	parts := strings.Split(strings.ToLower(name), "/")
	for _, part := range parts {
		switch part {
		case ".ssh", "secrets", "credentials", ".netrc", ".npmrc", ".pypirc", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
			return true
		}
	}
	base := parts[len(parts)-1]
	switch base {
	case ".env.example", ".env.sample", ".env.template":
		return false
	}
	return base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx")
}

var pathChars = regexp.MustCompile(`^[^[:cntrl:]:\\]+$`)

func safeName(p string) bool {
	if p == "" || p == "." || len(p) > 512 || !utf8.ValidString(p) || !filepath.IsLocal(p) || filepath.Clean(p) != p || !pathChars.MatchString(p) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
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
		if !safeName(v.Path) || v.Start < 0 || v.Start > 8<<20 || v.End < 0 || v.End > 8<<20 {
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

type metadataOnly string

func (m metadataOnly) Error() string { return string(m) }
func (s Source) lines(name string) ([]string, error) {
	if !safeName(name) {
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
	if bytes.HasPrefix(b, []byte(metadataPrefix)) {
		return nil, metadataOnly(b[1:])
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
		if info, ok := err.(metadataOnly); ok {
			fmt.Fprintf(&out, "\n%s %s\n", v.Path, info)
			continue
		}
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
var AnchorPattern = regexp.MustCompile(`vc1:[A-Za-z0-9._-]{1,80}:[0-9a-f]{40,64}:[^[:cntrl:]:\\]{1,512}:[0-9]{1,8}:[0-9]{1,8}:[0-9a-f]{64}`)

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
