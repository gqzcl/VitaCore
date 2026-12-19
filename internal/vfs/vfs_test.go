package vfs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vitacore/vitacore/internal/core"
)

func TestNormalizePath(t *testing.T) {
	valid := map[string]string{
		"":              "/",
		".":             "/",
		"/":             "/",
		"///":           "/",
		"kb/tech":       "/kb/tech",
		"/kb/tech/":     "/kb/tech",
		"/kb//tech///":  "/kb/tech",
		"/INDEX.md":     "/INDEX.md",
		"/models/工作/页.md": "/models/工作/页.md",
	}
	for in, want := range valid {
		got, err := NormalizePath(in)
		if err != nil || got != want {
			t.Errorf("NormalizePath(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}

	invalid := []string{
		"/../etc/passwd",
		"/kb/../sessions",
		"/kb/./tech",
		`kb\tech`,
		"/kb/a\x00b",
		"/kb/a\nb",
		"/" + strings.Repeat("a", 513),
	}
	for _, in := range invalid {
		if got, err := NormalizePath(in); !errors.Is(err, core.ErrVFSInvalidPath) {
			t.Errorf("NormalizePath(%q) = (%q, %v), want ErrVFSInvalidPath", in, got, err)
		}
	}
}

func TestEncodeDecodeSegmentRoundTrip(t *testing.T) {
	cases := []string{
		"codex:thread-123:01",
		"中文会话 名称?#%100",
		"simple_slug-v2.0",
		"qq:hakimi:aurabot:mask:abcd",
	}
	for _, raw := range cases {
		enc := EncodeSegment(raw)
		if strings.ContainsRune(enc, '/') || strings.ContainsRune(enc, '?') || strings.ContainsRune(enc, '#') {
			t.Errorf("EncodeSegment(%q) left unsafe delimiter in %q", raw, enc)
		}
		dec, err := DecodeSegment(enc)
		if err != nil || dec != raw {
			t.Errorf("DecodeSegment(%q) = (%q, %v), want (%q, nil)", enc, dec, err, raw)
		}
	}
	for _, bad := range []string{"", ".", "..", "%2e%2e", "a%2fb", "a%5cb", "a%00b", "%ZZ", "a%0Ab"} {
		if got, err := DecodeSegment(bad); !errors.Is(err, core.ErrVFSInvalidPath) {
			t.Errorf("DecodeSegment(%q) = (%q, %v), want ErrVFSInvalidPath", bad, got, err)
		}
	}
}

func TestSliceLines(t *testing.T) {
	content := "line1\nline2\nline3\nline4\nline5\n"
	got, start, end, total, more := sliceLines(content, 2, 2)
	if got != "line2\nline3" || start != 2 || end != 3 || total != 5 || !more {
		t.Fatalf("slice(2,2) = (%q, %d, %d, %d, %t)", got, start, end, total, more)
	}
	got, start, end, total, more = sliceLines(content, 4, 10)
	if got != "line4\nline5" || start != 4 || end != 5 || total != 5 || more {
		t.Fatalf("slice(4,10) = (%q, %d, %d, %d, %t)", got, start, end, total, more)
	}
	got, start, end, total, more = sliceLines(content, 9, 5)
	if got != "" || start != 9 || end != 5 || total != 5 || more {
		t.Fatalf("slice(9,5) = (%q, %d, %d, %d, %t)", got, start, end, total, more)
	}
	got, start, end, total, more = sliceLines("", 1, 10)
	if got != "" || start != 1 || end != 0 || total != 0 || more {
		t.Fatalf("slice empty = (%q, %d, %d, %d, %t)", got, start, end, total, more)
	}
	// Limit clamped to maxReadLine (400).
	var big strings.Builder
	for i := 1; i <= 500; i++ {
		big.WriteString("x\n")
	}
	_, start, end, total, more = sliceLines(big.String(), 1, 999)
	if start != 1 || end != maxReadLine || total != 500 || !more {
		t.Fatalf("slice clamped = (%d, %d, %d, %t)", start, end, total, more)
	}
}

func TestExtractSnippetAndLineHint(t *testing.T) {
	text := "第一行\n第二行\n这里有一个关键目标关键词在中间\n第四行"
	idx := strings.Index(text, "关键目标关键词")
	snip, line := extractSnippet(text, idx, idx+len("关键目标关键词"), 40)
	if line != 3 || !strings.Contains(snip, "关键目标关键词") {
		t.Fatalf("extractSnippet = (%q, %d)", snip, line)
	}

	long := strings.Repeat("甲", 100) + "NEEDLE" + strings.Repeat("乙", 100)
	nIdx := strings.Index(long, "NEEDLE")
	snip, line = extractSnippet(long, nIdx, nIdx+len("NEEDLE"), 40)
	if line != 1 || !strings.Contains(snip, "NEEDLE") || !strings.HasPrefix(snip, "…") || !strings.HasSuffix(snip, "…") {
		t.Fatalf("long extractSnippet = (%q, %d)", snip, line)
	}
}

func TestIncognitoAndInvalidRegex(t *testing.T) {
	svc := NewService(nil, nil, "test")
	ctx := context.Background()

	listRes, err := svc.List(ctx, core.VFSListRequest{Path: "/", ActiveMode: core.ModeIncognito})
	if err != nil || len(listRes.Entries) != 0 || len(listRes.ActiveScopes) != 0 {
		t.Fatalf("incognito list = (%+v, %v)", listRes, err)
	}
	if _, err := svc.Read(ctx, core.VFSReadRequest{Path: "/INDEX.md", ActiveMode: core.ModeIncognito}); !errors.Is(err, core.ErrVFSNotFound) {
		t.Fatalf("incognito read err = %v, want ErrVFSNotFound", err)
	}
	grepRes, err := svc.Grep(ctx, core.VFSGrepRequest{Pattern: "hello", ActiveMode: core.ModeIncognito})
	if err != nil || len(grepRes.Matches) != 0 {
		t.Fatalf("incognito grep = (%+v, %v)", grepRes, err)
	}
	if _, err := svc.Grep(ctx, core.VFSGrepRequest{Pattern: "[unclosed", Regex: true}); err == nil || !strings.Contains(err.Error(), "invalid regex") {
		t.Fatalf("invalid regex err = %v", err)
	}
	if _, err := svc.List(ctx, core.VFSListRequest{Path: "/../secret"}); !errors.Is(err, core.ErrVFSInvalidPath) {
		t.Fatalf("traversal list err = %v", err)
	}
}
