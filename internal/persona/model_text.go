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

func renderPersonaModelText(s *snapshot, mode core.PersonaMode, config modeConfig) (full, compact string) {
	var profile, shortProfile strings.Builder
	profile.WriteString("## L0 人格")
	forEachPersonaField(s, mode, config, func(field string, value any) {
		if voice, ok := value.(map[string]any); field == "voice_dna" && ok {
			voice = maps.Clone(voice)
			// Mode-specific guidance comes from the resolved mode, not the cross-mode voice matrix.
			delete(voice, "situational_shifts")
			if punctuation, ok := voice["punctuation_limits"].(map[string]any); ok {
				punctuation = maps.Clone(punctuation)
				delete(punctuation, "tilde_policy")
				if len(punctuation) == 0 {
					delete(voice, "punctuation_limits")
				} else {
					voice["punctuation_limits"] = punctuation
				}
			}
			value = voice
		}
		fmt.Fprintf(&profile, "\n\n### %s\n\n", personaFieldLabel(field))
		writePersonaValue(&profile, "", "", value)
	})
	shortProfile.WriteString("## L0 人格\n\n")
	writePersonaValue(&shortProfile, "", "名字", s.identity.DisplayName)
	writePersonaValue(&shortProfile, "", "角色定位", s.identity.Archetype)
	writePersonaValue(&shortProfile, "", "相处方式", s.identity.RelationshipStance)

	var active strings.Builder
	if len(s.rules) > 0 {
		active.WriteString("\n\n## 不可变规则\n\n")
		for _, rule := range s.rules {
			writePersonaValue(&active, "", rule.ID+" "+rule.Title, rule.Statement)
		}
	}
	if config.StyleDirective != "" {
		fmt.Fprintf(&active, "\n\n## 当前情境的表达指令\n\n%s", config.StyleDirective)
	}
	wroteExamples := false
	for _, anchor := range s.anchors {
		if !anchor.Static || anchor.Mode != mode {
			continue
		}
		if !wroteExamples {
			active.WriteString("\n\n## 当前情境的语气示例")
			wroteExamples = true
		}
		fmt.Fprintf(&active, "\n\n**用户**\n\n%s\n\n**助手**\n\n%s", anchor.UserUtterance, anchor.AssistantExemplar)
	}
	context := active.String()
	return filterModelPhrases("openai", strings.TrimSpace(profile.String())+context),
		filterModelPhrases("openai", strings.TrimSpace(shortProfile.String())+context)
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
