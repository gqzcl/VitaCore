package persona

import (
	"encoding/json"
)

func wireOverrides(family string, mode string, config voiceConfig, patch modelPatch) json.RawMessage {
	perMode, _ := patch.Thinking[mode].(map[string]any)
	level := defaultReasoningLevel(config)

	switch family {
	case "openai":
		return snapshotJSON(document{
			"store": false, "reasoning_effort": effort(perMode, "reasoning_effort", level),
		})
	case "claude":
		return snapshotJSON(document{
			"effort": effort(perMode, "effort", level),
		})
	case "gemini":
		return snapshotJSON(document{
			"thinking_level": effort(perMode, "thinking_level", level),
		})
	case "deepseek":
		enabled := thinkingEnabled(perMode, config)
		out := document{"enable_thinking": enabled}
		if enabled {
			out["reasoning_effort"] = effort(perMode, "reasoning_effort", level)
		}
		return snapshotJSON(out)
	case "qwen":
		enabled := thinkingEnabled(perMode, config)
		profile, temperature, topP := "non_thinking_mode", 0.7, 0.8
		if enabled {
			profile, temperature, topP = "thinking_mode", 0.6, 0.95
		}
		sampling, _ := patch.Sampling[profile].(map[string]any)
		return snapshotJSON(document{
			"enable_thinking": enabled, "preserve_thinking": false,
			"temperature": positiveNumber(sampling, "temperature", temperature),
			"top_p":       positiveNumber(sampling, "top_p", topP),
			"top_k":       positiveNumber(sampling, "top_k", 20),
		})
	default:
		return json.RawMessage("{}")
	}
}

func defaultReasoningLevel(config voiceConfig) string {
	switch config.ReasoningProfile {
	case "high":
		return "high"
	case "medium_high", "medium":
		return "medium"
	case "low":
		return "low"
	}
	return "medium"
}

func effort(config document, key, fallback string) string {
	if level, _ := config[key].(string); level != "" {
		return level
	}
	return fallback
}

func thinkingEnabled(config document, voice voiceConfig) bool {
	if enabled, ok := config["enable_thinking"].(bool); ok {
		return enabled
	}
	return voice.ReasoningProfile == "high" || voice.ReasoningProfile == "medium_high"
}

func positiveNumber(config document, key string, fallback float64) float64 {
	if value, _ := config[key].(float64); value > 0 {
		return value
	}
	return fallback
}
