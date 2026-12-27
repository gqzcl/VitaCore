package persona

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/core"
)

const dbStartupTimeout = 100 * time.Millisecond

// Compiler turns a read-only Git persona snapshot into model-specific prompts.
type Compiler struct {
	pool     *pgxpool.Pool
	tenantID string
	active   atomic.Pointer[snapshot]
	syncMu   sync.Mutex
	loadErr  error
}

var _ core.PersonaCompilerEx = (*Compiler)(nil)

// NewCompiler loads the tenant's active revision, falling back to the local repository.
func NewCompiler(pool *pgxpool.Pool, repoDir string, tenantID string) *Compiler {
	if tenantID == "" {
		tenantID = core.DefaultTenantID
	}
	c := &Compiler{pool: pool, tenantID: tenantID}
	if pool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), dbStartupTimeout)
		s, err := c.loadActiveRevision(ctx)
		cancel()
		if err == nil {
			c.active.Store(s)
			return c
		}
	}
	s, err := loadSnapshot(context.Background(), repoDir)
	c.loadErr = err
	c.active.Store(s)
	return c
}

// SyncFromGit reads the five persona documents and activates them as a revision.
func (c *Compiler) SyncFromGit(ctx context.Context, repoDir string) (string, error) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()

	s, err := loadSnapshot(ctx, repoDir)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.pool != nil {
		if err := c.saveRevision(ctx, s); err != nil {
			return "", err
		}
	}
	c.active.Store(s)
	return s.commitSHA, nil
}

// Compile renders the stable prefix and per-turn tail from a single snapshot.
func (c *Compiler) Compile(ctx context.Context, modelID string, turnCount int, switchedModel bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
	out, err := c.CompileWithOptions(ctx, core.CompileOptions{
		ModelID: modelID, TurnCount: turnCount, SwitchedModel: switchedModel, Packet: packet,
	})
	return out.CompiledPrompt, err
}

func (c *Compiler) CompileWithOptions(ctx context.Context, opts core.CompileOptions) (core.CompiledPromptEx, error) {
	if err := ctx.Err(); err != nil {
		return core.CompiledPromptEx{}, err
	}
	return c.compileAt(opts, time.Now())
}

func (c *Compiler) compileAt(opts core.CompileOptions, now time.Time) (core.CompiledPromptEx, error) {
	s, mode, config, err := c.voice()
	if err != nil {
		return core.CompiledPromptEx{}, err
	}
	config.tag = mode
	family := core.DetectModelFamily(opts.ModelID)
	patch := s.patchForModel(family, opts.ModelID)
	date := now.UTC().Format(time.DateOnly)
	l0, anchors := renderPrefix(s, family, mode, config, patch, date, opts.Packet.PinnedMentalModels)
	shell := l0 + anchors
	key := strings.Join([]string{family, s.commitSHA, date, shell}, "|")
	budget := core.BucketBudgetReport{
		Bucket1ToolsTokens: max(0, opts.ToolsTokens), Bucket2ShellTokens: core.EstimateTokens(l0),
		Bucket3AnchorsTokens: core.EstimateTokens(anchors), Bucket4HistoryTokens: max(0, opts.HistoryTokens),
		Bucket6OutputReserve: max(4096, opts.MinOutputTokens), TailCapTokens: 1800,
	}
	if opts.MaxContextTokens > 0 {
		remaining := opts.MaxContextTokens
		for _, used := range []int{budget.Bucket1ToolsTokens, budget.Bucket2ShellTokens,
			budget.Bucket3AnchorsTokens, budget.Bucket4HistoryTokens, budget.Bucket6OutputReserve} {
			remaining = max(0, remaining-used)
		}
		budget.TailCapTokens = min(budget.TailCapTokens, remaining)
	}
	tail := renderTail(s.anchors, family, config, opts, &budget)
	budget.Bucket5TailTokens = core.EstimateTokens(tail)
	return core.CompiledPromptEx{
		CompiledPrompt: core.CompiledPrompt{
			TargetModelFamily: family, PersonaCommitSHA: s.commitSHA,
			PrefixCacheKey: fmt.Sprintf("%x", sha256.Sum256([]byte(key))), StaticSystemShell: shell,
			EphemeralTailText: tail, WireOverrides: wireOverrides(family, mode, config, patch),
		},
		Budget: budget,
	}, nil
}

// GetPersonaContext describes the active L0 snapshot.
func (c *Compiler) GetPersonaContext(ctx context.Context) (core.PersonaContext, error) {
	return c.GetPersonaContextForModel(ctx, "")
}

// GetPersonaContextForModel lets MCP clients select presentation.
func (c *Compiler) GetPersonaContextForModel(ctx context.Context, modelID string) (core.PersonaContext, error) {
	if err := ctx.Err(); err != nil {
		return core.PersonaContext{}, err
	}
	s, mode, config, err := c.voice()
	if err != nil {
		return core.PersonaContext{}, err
	}
	ruleIDs := make([]string, 0, len(s.rules))
	for _, rule := range s.rules {
		ruleIDs = append(ruleIDs, rule.ID)
	}
	family := "mcp"
	if strings.TrimSpace(modelID) != "" {
		family = core.DetectModelFamily(modelID)
	}
	patch := s.patchForModel(family, modelID)
	full, examples := renderPrefix(s, family, mode, config, patch, "", nil)
	short := renderInstructions(s, family, config, patch, "", true)
	shellFamily, shellPatch := family, patch
	if family == "mcp" {
		shellFamily, shellPatch = "openai", s.patchFor("openai")
	}
	shell, staticExamples := renderPrefix(s, shellFamily, mode, config, shellPatch, time.Now().UTC().Format(time.DateOnly), nil)
	return core.PersonaContext{
		PersonaID: s.personaID, DisplayName: s.identity.DisplayName, PlayfulShortName: s.identity.PlayfulShortName,
		GitCommitSHA: s.commitSHA, CanonicalHash: s.hash,
		StyleDirective: config.StyleDirective,
		AllowedDomains: core.ResolveEffectiveScopes(nil), BlockedDomains: []string{"diary"},
		TildeAllowed: config.TildeAllowed, PlayfulAllowed: config.PlayfulSelfAllowed,
		StaticShell:      shell + staticExamples,
		ModelText:        strings.TrimSpace(full + examples),
		CompactModelText: strings.TrimSpace(short),
		ImmutableRuleIDs: ruleIDs, ReadOnlyL0: true,
	}, nil
}

func (c *Compiler) voice() (*snapshot, string, voiceConfig, error) {
	s := c.active.Load()
	if s == nil {
		return nil, "", voiceConfig{}, fmt.Errorf("load persona snapshot: %w", c.loadErr)
	}
	mode := s.voiceTag
	config, ok := s.voices[mode]
	if !ok {
		return nil, "", voiceConfig{}, fmt.Errorf("unknown persona mode %q", mode)
	}
	return s, mode, config, nil
}

func (c *Compiler) Overview() PersonaOverview {
	s := c.active.Load()
	return buildOverview(s)
}

func (s *snapshot) patchFor(family string) modelPatch {
	return s.patchForModel(family, "")
}

// Lower priorities sort first, as in ListModelCalibrationPatches. Resolve
// ties by specificity. An unmatched model alias uses the broad family preset.
func (s *snapshot) patchForModel(family, id string) modelPatch {
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	var best, fallback modelPatch
	var priority int32
	for _, p := range s.patches {
		if p.Family != family {
			continue
		}
		pattern := strings.ToLower(p.Pattern)
		prefix := strings.TrimRight(pattern, "%*")
		wildcard := prefix != pattern
		if wildcard && (fallback.Family == "" || len(pattern) < len(fallback.Pattern)) {
			fallback = p
		}
		if id == "" || !(id == pattern || wildcard && strings.HasPrefix(id, prefix)) {
			continue
		}
		rank := int32(100)
		if p.Priority != nil {
			rank = *p.Priority
		}
		if best.Family == "" || rank < priority || rank == priority && (id == pattern || strings.ToLower(best.Pattern) != id && len(pattern) > len(best.Pattern)) {
			best, priority = p, rank
		}
	}
	if best.Family != "" {
		return best
	}
	return fallback
}

// ReadActiveContext resolves the latest human-owned revision for a separate
// background process without changing the compiler.
func (c *Compiler) ReadActiveContext(ctx context.Context, model string) (core.PersonaContext, error) {
	if c.pool == nil {
		p, err := c.GetPersonaContextForModel(ctx, model)
		return p, err
	}
	s, err := c.loadActiveRevision(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		s = c.active.Load()
	} else if err != nil {
		return core.PersonaContext{}, err
	}
	view := &Compiler{loadErr: c.loadErr}
	view.active.Store(s)
	p, err := view.GetPersonaContextForModel(ctx, model)
	return p, err
}
