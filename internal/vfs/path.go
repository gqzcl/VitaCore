package vfs

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/core"
)

const (
	maxVFSPathBytes = 512
	defaultReadLine = 120
	maxReadLine     = 400
	defaultListCap  = 50
	maxListCap      = 200
	defaultGrepCap  = 30
	maxGrepCap      = 100
)

// NormalizePath validates and canonicalizes a virtual filesystem path.
func NormalizePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || p == "." || p == "/" {
		return "/", nil
	}
	if len(p) > maxVFSPathBytes {
		return "", fmt.Errorf("%w: path exceeds %d bytes", core.ErrVFSInvalidPath, maxVFSPathBytes)
	}
	if strings.ContainsRune(p, 0) || strings.ContainsRune(p, '\\') {
		return "", fmt.Errorf("%w: forbidden character", core.ErrVFSInvalidPath)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control character", core.ErrVFSInvalidPath)
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	rawParts := strings.Split(p, "/")
	parts := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: relative segment %q", core.ErrVFSInvalidPath, seg)
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "/", nil
	}
	return "/" + strings.Join(parts, "/"), nil
}

func splitPath(p string) []string {
	if p == "" || p == "/" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(p, "/"), "/")
}

// EncodeSegment keeps safe ASCII and printable non-ASCII UTF-8 runes literal,
// percent-encoding path delimiters, whitespace, control characters, and URI specials.
func EncodeSegment(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	const hex = "0123456789ABCDEF"
	for _, r := range raw {
		keep := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == ':'
		if !keep && r >= 128 && unicode.IsPrint(r) && !unicode.IsSpace(r) {
			keep = true
		}
		if keep {
			b.WriteRune(r)
			continue
		}
		var buf [utf8.UTFMax]byte
		n := utf8.EncodeRune(buf[:], r)
		for _, by := range buf[:n] {
			b.WriteByte('%')
			b.WriteByte(hex[by>>4])
			b.WriteByte(hex[by&0x0f])
		}
	}
	return b.String()
}

// DecodeSegment unescapes a single virtual path segment and rejects traversal.
func DecodeSegment(seg string) (string, error) {
	if seg == "" || strings.ContainsRune(seg, 0) {
		return "", fmt.Errorf("%w: empty segment", core.ErrVFSInvalidPath)
	}
	decoded, err := url.PathUnescape(seg)
	if err != nil {
		return "", fmt.Errorf("%w: invalid escape", core.ErrVFSInvalidPath)
	}
	if decoded == "" || decoded == "." || decoded == ".." ||
		strings.ContainsRune(decoded, '/') || strings.ContainsRune(decoded, '\\') ||
		strings.ContainsRune(decoded, 0) {
		return "", fmt.Errorf("%w: invalid decoded segment", core.ErrVFSInvalidPath)
	}
	for _, r := range decoded {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control character in segment", core.ErrVFSInvalidPath)
		}
	}
	return decoded, nil
}

func sliceLines(content string, startLine, limit int) (sliced string, start, end, total int, hasMore bool) {
	if startLine < 1 {
		startLine = 1
	}
	if limit <= 0 {
		limit = defaultReadLine
	}
	if limit > maxReadLine {
		limit = maxReadLine
	}
	trimmed := strings.TrimSuffix(content, "\n")
	if trimmed == "" {
		return "", 1, 0, 0, false
	}
	lines := strings.Split(trimmed, "\n")
	total = len(lines)
	if startLine > total {
		return "", startLine, total, total, false
	}
	end = min(startLine+limit-1, total)
	hasMore = end < total
	return strings.Join(lines[startLine-1:end], "\n"), startLine, end, total, hasMore
}

func extractSnippet(text string, matchStart, matchEnd, maxRunes int) (snippet string, lineHint int) {
	if maxRunes <= 0 {
		maxRunes = 180
	}
	if matchStart < 0 {
		matchStart = 0
	}
	if matchStart > len(text) {
		matchStart = len(text)
	}
	if matchEnd < matchStart {
		matchEnd = matchStart
	}
	if matchEnd > len(text) {
		matchEnd = len(text)
	}
	lineHint = 1 + strings.Count(text[:matchStart], "\n")

	runes := []rune(text)
	rStart := utf8.RuneCountInString(text[:matchStart])
	rEnd := utf8.RuneCountInString(text[:matchEnd])
	if rEnd > len(runes) {
		rEnd = len(runes)
	}
	if rStart > rEnd {
		rStart = rEnd
	}
	windowStart := max(0, rStart-(maxRunes-(rEnd-rStart))/2)
	if rEnd-rStart >= maxRunes {
		windowStart = rStart
	}
	windowEnd := min(len(runes), windowStart+maxRunes)
	if windowEnd == len(runes) && len(runes) > maxRunes {
		windowStart = max(0, windowEnd-maxRunes)
	}
	var b strings.Builder
	if windowStart > 0 {
		b.WriteRune('…')
	}
	for _, r := range runes[windowStart:windowEnd] {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	if windowEnd < len(runes) {
		b.WriteRune('…')
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	return cleaned, lineHint
}

func compactPreview(text string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 96
	}
	s := strings.Join(strings.Fields(text), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

func clampLimit(limit, fallback, ceiling int) int {
	if limit <= 0 {
		return fallback
	}
	return min(limit, ceiling)
}

func paginate[T any](items []T, offset, limit int) (page []T, total int, hasMore bool) {
	total = len(items)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []T{}, total, false
	}
	end := min(offset+limit, total)
	return items[offset:end], total, end < total
}

func yamlQuote(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(s, ":\n\r\t#[]{},&*!|>'\"%@`") ||
		strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") ||
		strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?")
	if !needsQuote {
		return s
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + replacer.Replace(s) + `"`
}
