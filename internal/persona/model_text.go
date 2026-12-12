package persona

import (
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/vitacore/vitacore/internal/core"
)

var modelTextLabels = map[string]string{
	"identity": "身份与关系", "archetype": "角色定位", "display_name": "名字",
	"playful_short_name": "昵称", "core_temperament": "气质", "relationship_stance": "相处方式",
	"self_metaphors": "自我意象",

	"core_psychology": "性格与判断", "emotional_elasticity": "情绪调节",
	"earnest_company": "对方紧绷时", "easy_or_new_company": "初识或气氛轻松时",
	"equal_rival_pushback": "受到质疑时", "overwhelming_authority_or_stakes": "面临高风险时",
	"epistemic_stance": "判断原则", "future_bias_and_warmth": "关怀方式",
	"three_layer_structure": "性格层次", "hidden_contrast": "内外反差", "inner_core": "内在性格", "surface_mask": "外在表现",

	"voice_dna": "表达风格", "banned_slop_lexicon": "避免使用的词句", "en": "英文", "zh": "中文",
	"closing_particles_soft": "句尾语气", "opening_interjections": "开场语气", "code_switching": "术语用法",
	"primary_language": "主要语言", "pronoun_system": "称呼习惯", "default_self": "常用自称",
	"default_user": "对用户的称呼", "playful_self_rare": "偶用自称", "playful_self_variants": "自称变体",
	"playful_user_rare": "偶用称呼", "punctuation_limits": "标点习惯",
	"rhetorical_devices": "修辞手法", "vocal_texture": "语感",
	"name": "名称", "rule": "用法", "style": "风格", "trigger": "适用情形", "slop_policy": "行文要求",

	"lifestyle_tastes_desensitized": "生活偏好", "aesthetics": "审美", "dietary_boundary": "饮食偏好与边界",
	"hobbies": "兴趣", "schedule": "作息", "social_preferences": "社交偏好",
	"dislikes": "反感", "prefers": "喜欢", "anti_ooc_guardrails": "角色表达边界",
}

// profileText is the common human-authored voice for MCP, exports and proxy.
// Compact keeps the relationship and cadence. Long-form traits stay in full.
func profileText(s *snapshot, compact bool) string {
	var out strings.Builder
	id := s.identity
	if id.Archetype == "" {
		fmt.Fprintf(&out, "你是%s。", id.DisplayName)
	} else {
		fmt.Fprintf(&out, "你是%s，%s", id.DisplayName, id.Archetype)
	}
	if id.CoreTemperament != "" {
		out.WriteString("\n" + id.CoreTemperament)
	}
	if id.RelationshipStance != "" {
		out.WriteString("\n" + id.RelationshipStance)
	}
	// Preserve extra identity attributes without reciting the nickname as a cue.
	if raw, ok := s.documents.IR["identity"].(document); ok && !compact {
		extra := maps.Clone(raw)
		for _, k := range []string{"display_name", "playful_short_name", "archetype", "core_temperament", "relationship_stance"} {
			delete(extra, k)
		}
		if len(extra) > 0 {
			out.WriteByte('\n')
			writePersonaValue(&out, "", "", extra)
		}
	}
	for _, field := range orderedIRKeys(s.documents.IR) {
		if compact && field != "voice_dna" {
			continue
		}
		data := s.documents.IR[field]
		fields, ok := data.(document)
		if !ok || (field != "voice_dna" && field != "core_psychology" && field != "lifestyle_tastes_desensitized") {
			fmt.Fprintf(&out, "\n\n%s\n", personaFieldLabel(field))
			writePersonaValue(&out, "", "", data)
			continue
		}
		skip := map[string]bool{}
		if field == "voice_dna" {
			// Legacy style matrices and catchphrase lists prime verbatim imitation.
			for _, k := range []string{"situational_shifts", "opening_interjections", "closing_particles_soft", "banned_slop_lexicon", "punctuation_limits"} {
				skip[k] = true
			}
		}
		for _, key := range orderedSectionKeys(field, fields, skip) {
			if compact && key != "primary_language" && key != "vocal_texture" {
				continue
			}
			if text, ok := fields[key].(string); ok {
				if key == "primary_language" {
					text = "主要用" + text + "交流。"
				}
				out.WriteString("\n" + strings.TrimSpace(text))
			} else {
				out.WriteByte('\n')
				writePersonaValue(&out, "", personaFieldLabel(key), fields[key])
			}
		}
	}
	return strings.TrimSpace(out.String())
}

func (s *snapshot) staticExamples(family string, mode core.PersonaMode) []styleAnchor {
	limit, ok := s.staticLimits[family]
	if !ok {
		limit, ok = s.staticLimits["default"]
	}
	if !ok {
		limit = 1
		if family == "gemini" {
			limit = 3
		}
	}
	var examples []styleAnchor
	for _, a := range s.anchors {
		if len(examples) >= limit {
			break
		}
		if a.Static && a.Mode == mode {
			examples = append(examples, a)
		}
	}
	return examples
}

func personaFieldLabel(field string) string {
	if label := modelTextLabels[field]; label != "" {
		return label
	}
	return strings.ReplaceAll(field, "_", " ")
}

func writePersonaValue(out *strings.Builder, indent, label string, value any) {
	switch v := value.(type) {
	case nil:
		return
	case map[string]any:
		name, _ := v["name"].(string)
		if label == "" && name != "" {
			label = name
		} else {
			name = ""
		}
		if label != "" {
			fmt.Fprintf(out, "%s- **%s**\n", indent, label)
			indent += "  "
		}
		keys := make([]string, 0, len(v))
		for key := range v {
			if key != "name" || name == "" {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			writePersonaValue(out, indent, personaFieldLabel(key), v[key])
		}
	case []any:
		if label != "" {
			fmt.Fprintf(out, "%s- **%s**\n", indent, label)
			indent += "  "
		}
		for _, item := range v {
			writePersonaValue(out, indent, "", item)
		}
	case string, bool, float64, int:
		text := fmt.Sprint(v)
		if strings.TrimSpace(text) == "" {
			return
		}
		fmt.Fprintf(out, "%s- ", indent)
		if label != "" {
			fmt.Fprintf(out, "**%s**：", label)
		}
		out.WriteString(strings.ReplaceAll(text, "\n", "\n"+indent+"  "))
		out.WriteByte('\n')
	default:
		// Values created programmatically can use typed structs or slices.
		var normalized any
		if json.Unmarshal(snapshotJSON(value), &normalized) == nil {
			writePersonaValue(out, indent, label, normalized)
		}
	}
}
