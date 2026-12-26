package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
	"golang.org/x/text/unicode/norm"
)

// Defense removes transient prompt data and credentials before persistence or extraction.
type Defense struct{}

var _ core.MemoryDefense = Defense{}

var ephemeralTag = regexp.MustCompile(`(?i)</?vitacore_ephemeral(?:\s+(?:"[^"]*"|'[^']*'|[^"'<>])*)?\s*/?>`)

func (Defense) StripEphemeralBlocks(s string) string {
	var out strings.Builder
	depth, start := 0, 0
	for _, loc := range ephemeralTag.FindAllStringIndex(s, -1) {
		tag := s[loc[0]:loc[1]]
		if depth == 0 && strings.HasPrefix(tag, "</") {
			continue
		}
		if depth == 0 {
			out.WriteString(s[start:loc[0]])
		}
		switch {
		case strings.HasPrefix(tag, "</"):
			depth = max(0, depth-1)
		case !strings.HasSuffix(tag, "/>"):
			depth++
		}
		start = loc[1]
	}
	if depth == 0 {
		out.WriteString(s[start:])
	}
	return out.String()
}

func (Defense) StripInvisibleAndCDATA(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 0xe0000 && r <= 0xe007f,
			r >= 0x200b && r <= 0x200f,
			r >= 0x202a && r <= 0x202e,
			r >= 0x2060 && r <= 0x206f,
			r == 0xfeff || r == 0:
			return -1
		default:
			return r
		}
	}, s)
	return strings.NewReplacer("<![CDATA[", "", "]]>", "").Replace(s)
}

type secretRule struct {
	re         *regexp.Regexp
	leftBound  func(byte) bool
	rightBound func(byte) bool
}

func isTokenChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isTokenOrColonChar(b byte) bool {
	return isTokenChar(b) || b == ':'
}

func isBase64SecretChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '/' || b == '+'
}

var secretRules = func() []secretRule {
	specs := []struct {
		pattern    string
		leftBound  func(byte) bool
		rightBound func(byte) bool
	}{
		{`sk-proj-[A-Za-z0-9_-]{16,}`, isTokenChar, nil},
		{`sk-ant-[A-Za-z0-9_-]{16,}`, isTokenChar, nil},
		{`sk-svcacct-[A-Za-z0-9_-]{16,}`, isTokenChar, nil},
		{`sk-[A-Za-z0-9]{20,}`, isTokenChar, isTokenChar},
		{`(?:AKIA|ASIA)[A-Z0-9]{16}`, isTokenChar, isTokenChar},
		{`(?i)["']?\baws_secret_access_key["']?\s*[:=]\s*["']?[A-Za-z0-9/+]{40}`, nil, isBase64SecretChar},
		{`ghp_[A-Za-z0-9]{20,}`, isTokenChar, nil},
		{`gho_[A-Za-z0-9]{20,}`, isTokenChar, nil},
		{`ghs_[A-Za-z0-9]{20,}`, isTokenChar, nil},
		{`ghu_[A-Za-z0-9]{20,}`, isTokenChar, nil},
		{`github_pat_[A-Za-z0-9_]{20,}`, isTokenChar, nil},
		{`glpat-[A-Za-z0-9_-]{15,}`, isTokenChar, nil},
		{`xoxb-[A-Za-z0-9-]{10,}`, isTokenChar, nil},
		{`xoxp-[A-Za-z0-9-]{10,}`, isTokenChar, nil},
		{`sk_live_[A-Za-z0-9]{16,}`, isTokenChar, nil},
		{`rk_live_[A-Za-z0-9]{16,}`, isTokenChar, nil},
		{`AIza[A-Za-z0-9_-]{35}`, isTokenChar, isTokenChar},
		{`eyJ[A-Za-z0-9_-]{4,}\.eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`, isTokenChar, nil},
		{`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----.*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`, nil, nil},
		{`(?i)\b(?:postgres(?:ql)?|mysql|rediss?|mongodb(?:\+srv)?|amqp)://[^\s:/@<>$]*:[^\s/@<>$]+@[^\s<>"']+`, nil, nil},
		{`hf_[A-Za-z0-9]{16,}`, isTokenChar, nil},
		{`(?:bot)?[0-9]{8,12}:[A-Za-z0-9_-]{30,}`, isTokenOrColonChar, nil},
		{`SK[0-9a-fA-F]{32}`, isTokenChar, isTokenChar},
		{`SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{30,}`, isTokenChar, nil},
	}
	rules := make([]secretRule, 0, len(specs))
	for _, spec := range specs {
		rules = append(rules, secretRule{
			re:         regexp.MustCompile(spec.pattern),
			leftBound:  spec.leftBound,
			rightBound: spec.rightBound,
		})
	}
	return rules
}()

const redactedSecret = "[REDACTED_SECRET]"

func (Defense) RedactSecrets(s string) (string, int) {
	return redactSecrets(s, false)
}

// RedactSourceSecrets preserves physical line numbers even for multi-line
// private keys. Memory cleaning retains its existing compact replacement.
func (Defense) RedactSourceSecrets(s string) string {
	text, _ := redactSecrets(s, true)
	return text
}

func redactSecrets(s string, preserveLines bool) (string, int) {
	var matches [][]int
	for _, rule := range secretRules {
		for _, loc := range rule.re.FindAllStringIndex(s, -1) {
			if rule.leftBound != nil && loc[0] > 0 && rule.leftBound(s[loc[0]-1]) {
				continue
			}
			if rule.rightBound != nil && loc[1] < len(s) && rule.rightBound(s[loc[1]]) {
				continue
			}
			matches = append(matches, loc)
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i][0] < matches[j][0] })
	var out strings.Builder
	end, count := 0, 0
	for _, loc := range matches {
		if loc[0] >= end {
			out.WriteString(s[end:loc[0]])
			out.WriteString(redactedSecret)
			count++
		}
		// Count only the newly covered suffix of overlapping matches.
		if start := max(end, loc[0]); preserveLines && start < loc[1] {
			out.WriteString(strings.Repeat("\n", strings.Count(s[start:loc[1]], "\n")))
		}
		end = max(end, loc[1])
	}
	out.WriteString(s[end:])
	return out.String(), count
}

func (Defense) ComputeChainHash(prevChainHash, role, cleanContent string) string {
	return hashUTF8(prevChainHash + "\x1f" + role + "\x1f" + norm.NFC.String(cleanContent))
}

func canonicalHash(s string) string {
	return hashUTF8(norm.NFC.String(s))
}

func hashUTF8(s string) string {
	digest := sha256.Sum256([]byte(s))
	return hex.EncodeToString(digest[:])
}

// CleanText strips ephemeral blocks, invisible characters, and secrets, and NFC-normalizes text.
func (d Defense) CleanText(s string) (string, int) {
	return d.clean(s)
}

func (d Defense) clean(s string) (string, int) {
	s = d.StripEphemeralBlocks(s)
	s = d.StripEphemeralBlocks(d.StripInvisibleAndCDATA(s))
	s, count := d.RedactSecrets(s)
	return norm.NFC.String(s), count
}

func (d Defense) SanitizeTurn(ctx context.Context, raw, previous string, meta core.SanitizedTurn) (core.SanitizedTurn, error) {
	if err := ctx.Err(); err != nil {
		return core.SanitizedTurn{}, err
	}
	meta.CleanContent, meta.RedactedSecrets = d.clean(raw)
	reasoning, count := d.clean(meta.ReasoningText)
	meta.ReasoningText = reasoning
	meta.RedactedSecrets += count
	meta.TurnChainHash = d.ComputeChainHash(previous, meta.Role, meta.CleanContent)
	return meta, ctx.Err()
}
