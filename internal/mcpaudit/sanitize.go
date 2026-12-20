package mcpaudit

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vitacore/vitacore/internal/memory"
)

const defaultMaxFieldBytes = 32 * 1024

// ContentSnapshot captures one MCP CallToolResult content item before async sanitization.
type ContentSnapshot struct {
	Type      string
	Text      string
	MIMEType  string
	URI       string
	Name      string
	DataBytes int
}

// Event captures a single MCP tools/call execution for asynchronous audit logging.
type Event struct {
	Timestamp         time.Time
	Transport         string
	Principal         string
	SessionID         string
	ClientName        string
	ClientVersion     string
	TenantID          string
	EffectiveMode     string
	ForceWorkMode     bool
	EntryTool         string
	Action            string
	Grouped           bool
	RequestID         string
	RawArguments      []byte
	Duration          time.Duration
	IsError           bool
	Error             string
	RedactOutput      bool
	Content           []ContentSnapshot
	StructuredRawJSON []byte
}

// ContentRecord is the sanitized representation of a model-visible MCP content item.
type ContentRecord struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	MIMEType  string `json:"mime_type,omitempty"`
	URI       string `json:"uri,omitempty"`
	Name      string `json:"name,omitempty"`
	DataBytes int    `json:"data_bytes,omitempty"`
}

// AuditRecord is the JSONL line written to the private audit file.
type AuditRecord struct {
	Timestamp         string          `json:"ts"`
	AuditVersion      int             `json:"audit_version"`
	PID               int             `json:"pid"`
	Transport         string          `json:"transport,omitempty"`
	Principal         string          `json:"principal,omitempty"`
	SessionID         string          `json:"session_id,omitempty"`
	ClientName        string          `json:"client_name,omitempty"`
	ClientVersion     string          `json:"client_version,omitempty"`
	TenantID          string          `json:"tenant_id,omitempty"`
	EffectiveMode     string          `json:"effective_mode,omitempty"`
	ForceWorkMode     bool            `json:"force_work_mode,omitempty"`
	EntryTool         string          `json:"entry_tool"`
	Action            string          `json:"action,omitempty"`
	Grouped           bool            `json:"grouped"`
	RequestID         string          `json:"request_id,omitempty"`
	Arguments         any             `json:"arguments,omitempty"`
	DurationMS        float64         `json:"duration_ms"`
	IsError           bool            `json:"is_error"`
	Error             string          `json:"error,omitempty"`
	Content           []ContentRecord `json:"content,omitempty"`
	StructuredContent any             `json:"structured_content,omitempty"`
	RedactedCount     int             `json:"redacted_count,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
}

var (
	auditDefense = memory.Defense{}

	vaultURLPattern = regexp.MustCompile(`(?i)(?:https?://[^\s"'<>\]\)]+)?/vault/#[A-Za-z0-9_-]+`)
	authHdrPattern  = regexp.MustCompile(`(?im)\b(x-memory-api-key|x-admin-api-key|authorization|proxy-authorization|x-api-key|cookie|set-cookie)\b\s*:\s*([^\r\n,;]+)`)
	emailPattern    = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	phonePattern    = regexp.MustCompile(`(^|[^0-9A-Za-z_-])((?:\+?86[-\s]?)?1[3-9]\d{9})($|[^0-9A-Za-z_-])`)
	idCardPattern   = regexp.MustCompile(`(^|[^0-9A-Za-z_-])([1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx])($|[^0-9A-Za-z_-])`)
	personalTagLine = regexp.MustCompile(`(?m)^([^\n]*\[(?:[^\]]*\|)?\s*(?:personal_life|diary)\s*\]\s*)(.+)$`)
)

var secretKeyNames = map[string]bool{
	"authorization":       true,
	"x-memory-api-key":    true,
	"x-admin-api-key":     true,
	"x-api-key":           true,
	"api_key":             true,
	"apikey":              true,
	"secret":              true,
	"secret_key":          true,
	"client_secret":       true,
	"access_token":        true,
	"refresh_token":       true,
	"id_token":            true,
	"token":               true,
	"password":            true,
	"passwd":              true,
	"private_key":         true,
	"credential":          true,
	"credentials":         true,
	"cookie":              true,
	"set-cookie":          true,
	"proxy-authorization": true,
}

var vaultKeyNames = map[string]bool{
	"ticket":    true,
	"vault_url": true,
}

var personalLifeFields = map[string]bool{
	"content":           true,
	"summary":           true,
	"summary_text":      true,
	"new_content":       true,
	"body_markdown":     true,
	"markdown_content":  true,
	"text":              true,
	"raw_content":       true,
	"snippet":           true,
	"title":             true,
	"object_value":      true,
	"entry_text":        true,
	"fact_sentence":     true,
	"guidance_body":     true,
	"trigger_condition": true,
	"reason":            true,
	"query":             true,
}

type sanitizer struct {
	maxFieldBytes int
	redactedCount int
	truncated     bool
	personalTexts map[string]struct{}
}

func buildAuditRecord(ev Event, pid int, maxFieldBytes int) AuditRecord {
	if maxFieldBytes <= 0 {
		maxFieldBytes = defaultMaxFieldBytes
	}
	s := &sanitizer{
		maxFieldBytes: maxFieldBytes,
		personalTexts: make(map[string]struct{}),
	}

	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	rec := AuditRecord{
		Timestamp:     ts.UTC().Format(time.RFC3339Nano),
		AuditVersion:  1,
		PID:           pid,
		Transport:     ev.Transport,
		Principal:     ev.Principal,
		SessionID:     s.sanitizeText(ev.SessionID),
		ClientName:    s.sanitizeText(ev.ClientName),
		ClientVersion: s.sanitizeText(ev.ClientVersion),
		TenantID:      s.sanitizeText(ev.TenantID),
		EffectiveMode: s.sanitizeText(ev.EffectiveMode),
		ForceWorkMode: ev.ForceWorkMode,
		EntryTool:     s.sanitizeText(ev.EntryTool),
		Action:        s.sanitizeText(ev.Action),
		Grouped:       ev.Grouped,
		RequestID:     s.sanitizeText(ev.RequestID),
		DurationMS:    float64(ev.Duration.Microseconds()) / 1000.0,
		IsError:       ev.IsError,
	}

	if len(ev.RawArguments) > 0 {
		rec.Arguments = s.sanitizeJSONPayload(ev.RawArguments, ev.Action == "memory_forget")
	}

	if ev.RedactOutput {
		rec.Content = []ContentRecord{{Type: "text", Text: "[REDACTED_PERSONAL_LIFE]"}}
		rec.RedactedCount = s.redactedCount + 1
		rec.Truncated = s.truncated
		return rec
	}
	if len(ev.StructuredRawJSON) > 0 {
		rec.StructuredContent = s.sanitizeJSONPayload(ev.StructuredRawJSON, false)
	}

	if ev.Error != "" {
		rec.Error = s.sanitizeContentText(ev.Error)
	}

	if len(ev.Content) > 0 {
		rec.Content = make([]ContentRecord, 0, len(ev.Content))
		for _, item := range ev.Content {
			cr := ContentRecord{
				Type:      item.Type,
				MIMEType:  item.MIMEType,
				URI:       s.sanitizeText(item.URI),
				Name:      s.sanitizeText(item.Name),
				DataBytes: item.DataBytes,
			}
			if item.Text != "" {
				cr.Text = s.sanitizeContentText(item.Text)
			}
			rec.Content = append(rec.Content, cr)
		}
	}

	rec.RedactedCount = s.redactedCount
	rec.Truncated = s.truncated
	return rec
}

func (s *sanitizer) sanitizeJSONPayload(raw []byte, isMemoryForget bool) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return s.sanitizeText(trimmed)
	}
	return s.sanitizeValue(parsed, "", false, isMemoryForget, 0)
}

func (s *sanitizer) sanitizeValue(v any, keyHint string, inPersonalLife, isMemoryForget bool, depth int) any {
	if depth > 32 {
		s.truncated = true
		return "[TRUNCATED_DEPTH]"
	}

	switch val := v.(type) {
	case map[string]any:
		objPersonal := inPersonalLife || hasPersonalScope(val)
		isVaultGuide := strings.EqualFold(strField(val, "action"), "vault_request")
		out := make(map[string]any, len(val))
		for k, item := range val {
			lk := strings.ToLower(strings.TrimSpace(k))
			if secretKeyNames[lk] {
				if str, ok := item.(string); ok {
					s.collectPersonalText(str)
				}
				s.redactedCount++
				out[k] = "[REDACTED_SECRET]"
				continue
			}
			if vaultKeyNames[lk] {
				s.redactedCount++
				out[k] = "[REDACTED_VAULT]"
				continue
			}
			if lk == "narrative_diary" {
				if str, ok := item.(string); ok && str != "" {
					s.collectPersonalText(str)
					s.redactedCount++
					out[k] = fmt.Sprintf("[REDACTED_HUMAN_DIARY:len=%d]", len(str))
					continue
				}
			}
			if isVaultGuide && lk == "params" {
				s.redactedCount++
				out[k] = "[REDACTED_VAULT]"
				continue
			}
			if isMemoryForget && depth == 0 && (lk == "claim" || lk == "reason") {
				if str, ok := item.(string); ok && str != "" {
					s.collectPersonalText(str)
					s.redactedCount++
					out[k] = fmt.Sprintf("[REDACTED_FORGET_INPUT:len=%d]", len(str))
					continue
				}
			}
			if objPersonal && personalLifeFields[lk] {
				if str, ok := item.(string); ok && str != "" {
					s.collectPersonalText(str)
					s.redactedCount++
					out[k] = fmt.Sprintf("[REDACTED_PERSONAL_LIFE:len=%d]", len(str))
					continue
				}
			}
			out[k] = s.sanitizeValue(item, lk, objPersonal, isMemoryForget, depth+1)
		}
		return out

	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = s.sanitizeValue(item, keyHint, inPersonalLife, isMemoryForget, depth+1)
		}
		return out

	case string:
		if inPersonalLife && val != "" && (keyHint == "" || personalLifeFields[keyHint]) {
			s.collectPersonalText(val)
			s.redactedCount++
			return fmt.Sprintf("[REDACTED_PERSONAL_LIFE:len=%d]", len(val))
		}
		return s.sanitizeText(val)

	default:
		return val
	}
}

func hasPersonalScope(m map[string]any) bool {
	for _, key := range []string{"scope_domain", "scope"} {
		if raw, ok := m[key]; ok {
			if s, ok := raw.(string); ok {
				ls := strings.ToLower(strings.TrimSpace(s))
				if ls == "personal_life" || ls == "diary" {
					return true
				}
			}
		}
	}
	return false
}

func strField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func (s *sanitizer) collectPersonalText(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		s.personalTexts[trimmed] = struct{}{}
	}
}

func (s *sanitizer) sanitizeContentText(text string) string {
	if text == "" {
		return ""
	}
	if len(s.personalTexts) > 0 {
		items := make([]string, 0, len(s.personalTexts))
		for item := range s.personalTexts {
			// Line numbers and Markdown formatting can break a direct
			// substring replacement. Keep the typed, redacted result only.
			if strings.ContainsAny(item, "\r\n") {
				s.redactedCount++
				return "[REDACTED_PERSONAL_LIFE]"
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool {
			if len(items[i]) != len(items[j]) {
				return len(items[i]) > len(items[j])
			}
			return items[i] < items[j]
		})
		for _, item := range items {
			if strings.Contains(text, item) {
				text = strings.ReplaceAll(text, item, "[REDACTED_PERSONAL_LIFE]")
				s.redactedCount++
			}
		}
	}
	if personalTagLine.MatchString(text) {
		text = personalTagLine.ReplaceAllString(text, "${1}[REDACTED_PERSONAL_LIFE]")
		s.redactedCount++
	}
	return s.sanitizeText(text)
}

func (s *sanitizer) sanitizeText(text string) string {
	if text == "" {
		return ""
	}

	cleaned := auditDefense.StripInvisibleAndCDATA(text)
	cleaned = auditDefense.StripEphemeralBlocks(cleaned)

	if vaultURLPattern.MatchString(cleaned) {
		cleaned = vaultURLPattern.ReplaceAllStringFunc(cleaned, func(_ string) string {
			s.redactedCount++
			return "[REDACTED_VAULT_URL]"
		})
	}
	if authHdrPattern.MatchString(cleaned) {
		cleaned = authHdrPattern.ReplaceAllStringFunc(cleaned, func(match string) string {
			idx := strings.IndexByte(match, ':')
			if idx < 0 {
				return "[REDACTED_SECRET]"
			}
			s.redactedCount++
			return match[:idx+1] + " [REDACTED_SECRET]"
		})
	}

	cleaned, secretCount := auditDefense.RedactSecrets(cleaned)
	s.redactedCount += secretCount

	if emailPattern.MatchString(cleaned) {
		cleaned = emailPattern.ReplaceAllStringFunc(cleaned, func(_ string) string {
			s.redactedCount++
			return "[REDACTED_EMAIL]"
		})
	}
	cleaned = s.replaceBounded(cleaned, phonePattern, "[REDACTED_PHONE]")
	cleaned = s.replaceBounded(cleaned, idCardPattern, "[REDACTED_ID_CARD]")

	if len(cleaned) > s.maxFieldBytes {
		cleaned = truncateUTF8(cleaned, s.maxFieldBytes) + "...[TRUNCATED]"
		s.truncated = true
	}
	return cleaned
}

func (s *sanitizer) replaceBounded(text string, re *regexp.Regexp, replacement string) string {
	for range 2 {
		if !re.MatchString(text) {
			break
		}
		text = re.ReplaceAllStringFunc(text, func(m string) string {
			sub := re.FindStringSubmatch(m)
			if len(sub) != 4 {
				return m
			}
			s.redactedCount++
			return sub[1] + replacement + sub[3]
		})
	}
	return text
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}
