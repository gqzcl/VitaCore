package persona

import (
	"encoding/json"

	"github.com/vitacore/vitacore/internal/core"
)

func wireOverrides(family string, mode core.PersonaMode, config modeConfig, patch modelPatch) json.RawMessage {
	perMode, _ := patch.Thinking[string(mode)].(map[string]any)
	level := defaultReasoningLevel(mode, config)

	switch family {
	case "openai":
		return snapshotJSON(document{
			"store": false, "reasoning_effort": effort(perMode, "reasoning_effort", level),
			"resend_instructions_with_prev_id": true,
		})
	case "claude":
		return snapshotJSON(document{
			"effort": effort(perMode, "effort", level), "forbid_assistant_prefill": true,
		})
	case "gemini":
		return snapshotJSON(document{
			"thinking_level": effort(perMode, "thinking_level", level), "omit_ignored_sampling_params": true,
		})
	case "deepseek":
		work, _ := patch.Thinking[string(core.ModeWorkEngineering)].(map[string]any)
		return snapshotJSON(document{
			"reasoning_effort": effort(perMode, "reasoning_effort", effort(work, "reasoning_effort", "high")),
			"enable_thinking":  thinkingEnabled(perMode, mode, config),
		})
	case "qwen":
		enabled := thinkingEnabled(perMode, mode, config)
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

func defaultReasoningLevel(mode core.PersonaMode, config modeConfig) string {
	switch config.ReasoningProfile {
	case "high":
		return "high"
	case "medium_high", "medium":
		return "medium"
	case "low":
		return "low"
	}
	if level, ok := map[core.PersonaMode]string{
		core.ModeWorkEngineering: "high",
		core.ModeWorkAnalysis:    "medium",
		core.ModeCasualChat:      "low",
		core.ModeIncognito:       "medium",
	}[mode]; ok {
		return level
	}
	if config.IsolationPolicy == IsolationWorkIsolated {
		return "high"
	}
	return "medium"
}

func effort(config document, key, fallback string) string {
	if level, _ := config[key].(string); level != "" {
		return level
	}
	return fallback
}

func thinkingEnabled(config document, mode core.PersonaMode, modeCfg modeConfig) bool {
	if enabled, ok := config["enable_thinking"].(bool); ok {
		return enabled
	}
	return modeCfg.IsolationPolicy == IsolationWorkIsolated || mode == core.ModeWorkEngineering || mode == core.ModeWorkAnalysis
}

func positiveNumber(config document, key string, fallback float64) float64 {
	if value, _ := config[key].(float64); value > 0 {
		return value
	}
	return fallback
}
