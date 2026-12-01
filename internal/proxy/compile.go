package proxy

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

const maxPromptTime = 200 * time.Millisecond

type staticPromptKey struct {
	model string
	mode  core.PersonaMode
}

type staticPrompts struct {
	mu      sync.Mutex
	prompts map[staticPromptKey]core.CompiledPrompt
}

func (cache *staticPrompts) remember(key staticPromptKey, prompt core.CompiledPrompt) {
	if prompt.StaticSystemShell == "" {
		return
	}
	prompt.EphemeralTailText = ""
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.prompts == nil || len(cache.prompts) >= 256 {
		cache.prompts = make(map[staticPromptKey]core.CompiledPrompt)
	}
	cache.prompts[key] = prompt
}

func (cache *staticPrompts) fallback(key staticPromptKey) core.CompiledPrompt {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.prompts[key]
}

func (h *Handler) compile(ctx context.Context, opts core.CompileOptions, req *core.RecallRequest) (core.CompiledPrompt, bool) {
	limit := maxPromptTime
	if ms := h.deps.Config.RecallTimeoutMS; ms > 0 && ms < int(maxPromptTime/time.Millisecond) {
		limit = time.Duration(ms) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var packet core.RecallPacket
	compiler, extended := h.deps.Compiler.(core.PersonaCompilerEx)
	key := staticPromptKey{model: opts.ModelID, mode: opts.Mode}
	compile := func(ctx context.Context, opts core.CompileOptions) (core.CompiledPrompt, bool) {
		return bounded(ctx, h.compileSlots, func() (core.CompiledPrompt, error) {
			if extended {
				out, err := compiler.CompileWithOptions(ctx, opts)
				return out.CompiledPrompt, err
			}
			return h.deps.Compiler.Compile(ctx, opts.ModelID, opts.Mode, opts.TurnCount, opts.SwitchedModel || opts.Compacted, opts.Packet)
		})
	}
	static := h.static.fallback(key)
	if h.deps.Retriever != nil && req.QueryText != "" && len(req.AllowedScopes) > 0 {
		if h.cacheRecorder != nil && h.deps.Compiler != nil {
			// Resolve the base prefix before recall. A pinned briefing can change
			// the final key, which the proxy records after the second compile.
			prefixCtx, stopPrefix := context.WithTimeout(ctx, min(10*time.Millisecond, limit/4))
			prefixOpts := core.CompileOptions{ModelID: opts.ModelID, Mode: opts.Mode}
			if prefix, ok := compile(prefixCtx, prefixOpts); ok {
				prefix.EphemeralTailText = ""
				static = prefix
			}
			stopPrefix()
			req.PersonaCommitSHA, req.PrefixCacheKey = static.PersonaCommitSHA, static.PrefixCacheKey
		}
		// Leave time to render the static shell even if retrieval ignores cancellation.
		recallLimit := limit
		if h.deps.Compiler != nil {
			recallLimit -= min(10*time.Millisecond, limit/4)
		}
		recallCtx, stopRecall := context.WithTimeout(ctx, recallLimit)
		recallReq := *req
		recalled, ok := bounded(recallCtx, h.recallSlots, func() (core.RecallPacket, error) {
			return h.deps.Retriever.Recall(recallCtx, recallReq)
		})
		stopRecall()
		if !ok || recalled.Degraded {
			packet.Degraded = true
		} else {
			packet = filterRecall(recalled, req.AllowedScopes)
		}
	}
	if h.deps.Compiler == nil {
		return core.CompiledPrompt{}, packet.Degraded
	}

	opts.Packet = packet
	compiled, ok := compile(ctx, opts)
	if !ok {
		return static, true
	}
	if len(packet.PinnedMentalModels) == 0 {
		h.static.remember(key, compiled)
	}
	if packet.Degraded || opts.Mode == core.ModeIncognito && (!extended || !opts.Compacted) {
		compiled.EphemeralTailText = ""
	}
	return compiled, packet.Degraded
}

// A cancellation-ignoring dependency cannot hold up the caller or consume unbounded goroutines.
func bounded[T any](ctx context.Context, slots chan struct{}, call func() (T, error)) (T, bool) {
	var zero T
	if ctx.Err() != nil {
		return zero, false
	}
	select {
	case slots <- struct{}{}:
	default:
		return zero, false
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-slots }()
		value, err := call()
		done <- result{value: value, err: err}
	}()
	select {
	case out := <-done:
		return out.value, out.err == nil && ctx.Err() == nil
	case <-ctx.Done():
		return zero, false
	}
}

func filterRecall(packet core.RecallPacket, scopes []string) core.RecallPacket {
	allowed := make(map[string]bool, len(scopes))
	for _, scope := range scopes {
		allowed[scope] = true
	}
	filter := func(items []core.MemoryItem) []core.MemoryItem {
		var kept []core.MemoryItem
		for _, item := range items {
			if allowed[strings.ToLower(strings.TrimSpace(item.ScopeDomain))] {
				kept = append(kept, item)
			}
		}
		return kept
	}
	packet.ExplicitFacts = filter(packet.ExplicitFacts)
	packet.SubconsciousHints = filter(packet.SubconsciousHints)
	packet.GraveyardWarnings = filter(packet.GraveyardWarnings)
	return packet
}
