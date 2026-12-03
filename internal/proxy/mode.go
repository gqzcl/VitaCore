package proxy

import (
	"container/list"
	"strings"
	"sync"

	"github.com/vitacore/vitacore/internal/core"
)

const trackedSessions = 4096

// ModeTracker maintains bounded, concurrency-safe session state.
type ModeTracker struct {
	mu       sync.Mutex
	sessions map[string]*list.Element
	recent   list.List
}

type sessionMode struct {
	id        string
	mode      core.PersonaMode
	candidate core.PersonaMode
	family    string
	messages  int
}

func (t *ModeTracker) observe(session, explicit, latestUser string, workTools bool, model, previousModel string, messages int, toolContinuation bool) (core.PersonaMode, bool, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.sessions == nil {
		t.sessions = make(map[string]*list.Element)
	}
	entry := t.sessions[session]
	if entry == nil {
		entry = t.recent.PushFront(&sessionMode{id: session, mode: core.ModeCasualChat})
		t.sessions[session] = entry
		if len(t.sessions) > trackedSessions {
			oldest := t.recent.Back()
			delete(t.sessions, oldest.Value.(*sessionMode).id)
			t.recent.Remove(oldest)
		}
	}
	t.recent.MoveToFront(entry)
	state := entry.Value.(*sessionMode)
	// A one-message fluctuation (e.g. omitted prefill) does not imply compaction.
	drop := state.messages - messages
	compacted := messages > 0 && drop >= 2 && drop*3 >= state.messages
	replayedQuery := state.messages > 0 && toolContinuation
	state.messages = messages

	forced := explicitMode(explicit)
	if forced == "" {
		forced = commandMode(latestUser)
	}
	if forced == "" && workTools && state.mode == core.ModeCasualChat {
		forced = core.ModeWorkEngineering
	}
	if forced != "" {
		state.mode, state.candidate = forced, ""
	} else if state.mode != core.ModeIncognito && !replayedQuery {
		candidate, confidence := detectMode(latestUser)
		switch {
		case confidence <= 0.78 || candidate == state.mode:
			state.candidate = ""
		case state.candidate != candidate:
			state.candidate = candidate
		default:
			state.mode, state.candidate = candidate, ""
		}
	}

	previous := state.family
	if previousModel != "" {
		previous = core.DetectModelFamily(previousModel)
	}
	if model == "" {
		return state.mode, false, compacted
	}
	state.family = core.DetectModelFamily(model)
	return state.mode, previous != "" && previous != state.family, compacted
}

func explicitMode(value string) core.PersonaMode {
	mode := core.PersonaMode(strings.ToLower(strings.TrimSpace(value)))
	switch mode {
	case core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeCasualChat, core.ModeIncognito:
		return mode
	default:
		return ""
	}
}

func commandMode(text string) core.PersonaMode {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	switch strings.ToLower(fields[0]) {
	case "/work":
		return core.ModeWorkEngineering
	case "/analysis":
		return core.ModeWorkAnalysis
	case "/casual":
		return core.ModeCasualChat
	case "/incognito":
		return core.ModeIncognito
	default:
		return ""
	}
}

// Confidence is a rule score for explicit topic signals. Ambiguous text leaves the mode steady.
func detectMode(query string) (core.PersonaMode, float64) {
	text := strings.ToLower(strings.TrimSpace(query))
	switch {
	case containsAny(text, "debug ", "fix the bug", "implement ", "refactor ", "deploy ", "write code", "stack trace", "go test", "修复", "调试", "部署", "代码", "编译"):
		return core.ModeWorkEngineering, 0.90
	case containsAny(text, "analyze ", "analyse ", "evaluate ", "statistical", "data analysis", "分析", "评估", "统计"):
		return core.ModeWorkAnalysis, 0.86
	case containsAny(text, "just chat", "let's chat", "casual chat", "tell me a joke", "闲聊", "随便聊", "讲个笑话"):
		return core.ModeCasualChat, 0.88
	default:
		return "", 0
	}
}

func containsAny(text string, patterns ...string) bool {
	for _, pattern := range patterns {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}
