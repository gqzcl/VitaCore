package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/bits"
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

var secretPatterns = func() []*regexp.Regexp {
	patterns := []string{
		`sk-[A-Za-z0-9_-]{16,}`,
		`sk-proj-[A-Za-z0-9_-]{16,}`,
		`sk-ant-[A-Za-z0-9_-]{16,}`,
		`(?:AKIA|ASIA)[A-Z0-9]{16}`,
		`(?i)["']?\baws_secret_access_key["']?\s*[:=]\s*["']?[A-Za-z0-9/+]{40}`,
		`ghp_[A-Za-z0-9]{20,}`,
		`gho_[A-Za-z0-9]{20,}`,
		`ghs_[A-Za-z0-9]{20,}`,
		`github_pat_[A-Za-z0-9_]{20,}`,
		`glpat-[A-Za-z0-9_-]{15,}`,
		`xoxb-[A-Za-z0-9-]{10,}`,
		`xoxp-[A-Za-z0-9-]{10,}`,
		`sk_live_[A-Za-z0-9]{16,}`,
		`rk_live_[A-Za-z0-9]{16,}`,
		`AIza[A-Za-z0-9_-]{35}`,
		`(?i)\bBearer[ \t]+[A-Za-z0-9._~+/=-]+`,
		`eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`,
		`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----.*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`,
		`(?i)\b(?:postgres(?:ql)?|mysql|rediss?)://[^\s:/@]*:[^\s/@]+@[^\s<>"']+`,
		`hf_[A-Za-z0-9]{16,}`,
		`(?:bot)?[0-9]{6,12}:[A-Za-z0-9_-]{30,}`,
		`SK[0-9a-fA-F]{32}`,
		`SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{30,}`,
		`(?i)["']?\b(?:[a-z0-9_-]*[_-])?(?:api[_-]?key|secret(?:[_-](?:key|token))?|(?:access[_-]?)?token|password|passwd)["']?\s*[:=]\s*(?:"(?:\\.|[^"\\])+"|'(?:\\.|[^'\\])+'|[^\s,;{}\[\]"'，。；]+)`,
	}
	regexes := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		regexes = append(regexes, regexp.MustCompile(pattern))
	}
	return regexes
}()

const redactedSecret = "[REDACTED_SECRET]"

var entropyToken = regexp.MustCompile(`[A-Za-z0-9_~+/.=:@!#$%^&*?|-]{24,}`)

func hasSecretEntropy(s string) bool {
	var counts [128]int
	var classes uint
	for i := range len(s) {
		b := s[i]
		counts[b]++
		switch {
		case b >= 'A' && b <= 'Z':
			classes |= 1
		case b >= 'a' && b <= 'z':
			classes |= 2
		case b >= '0' && b <= '9':
			classes |= 4
		default:
			classes |= 8
		}
	}
	if bits.OnesCount(classes) < 3 {
		return false
	}
	var entropy float64
	for _, count := range counts {
		if count > 0 {
			p := float64(count) / float64(len(s))
			entropy -= p * math.Log2(p)
		}
	}
	return entropy >= 4.2
}

func (Defense) RedactSecrets(s string) (string, int) {
	var matches [][]int
	for _, pattern := range secretPatterns {
		matches = append(matches, pattern.FindAllStringIndex(s, -1)...)
	}
	for _, loc := range entropyToken.FindAllStringIndex(s, -1) {
		if hasSecretEntropy(s[loc[0]:loc[1]]) {
			matches = append(matches, loc)
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i][0] < matches[j][0] })
	var out strings.Builder
	end, count := 0, 0
	for _, loc := range matches {
		if loc[0] < end {
			end = max(end, loc[1])
			continue
		}
		out.WriteString(s[end:loc[0]])
		out.WriteString(redactedSecret)
		end = loc[1]
		count++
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
