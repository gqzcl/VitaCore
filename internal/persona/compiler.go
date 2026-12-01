package persona

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

var _ core.PersonaInspector = (*Compiler)(nil)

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
func (c *Compiler) Compile(_ context.Context, modelID string, mode core.PersonaMode, turnCount int, switchedModel bool, packet core.RecallPacket) (core.CompiledPrompt, error) {
	s, mode, config, err := c.resolveMode(mode)
	if err != nil {
		return core.CompiledPrompt{}, err
	}
	family := core.DetectModelFamily(modelID)
	patch := s.patchFor(family)
	date := time.Now().UTC().Format(time.DateOnly)
	shell := renderShell(s, family, mode, config, patch, date, packet.PinnedMentalModels)
	key := strings.Join([]string{family, s.commitSHA, string(mode), date, shell}, "|")
	return core.CompiledPrompt{
		TargetModelFamily: family,
		PersonaCommitSHA:  s.commitSHA,
		ActiveMode:        mode,
		PrefixCacheKey:    fmt.Sprintf("%x", sha256.Sum256([]byte(key))),
		StaticSystemShell: shell,
		EphemeralTailText: renderTail(s.anchors, mode, config, turnCount, switchedModel, packet),
		WireOverrides:     wireOverrides(family, mode, patch),
	}, nil
}

// GetPersonaContext describes the active L0 snapshot and requested mode.
func (c *Compiler) GetPersonaContext(_ context.Context, mode core.PersonaMode) (core.PersonaContext, error) {
	s, mode, config, err := c.resolveMode(mode)
	if err != nil {
		return core.PersonaContext{}, err
	}
	ruleIDs := make([]string, 0, len(s.rules))
	for _, rule := range s.rules {
		ruleIDs = append(ruleIDs, rule.ID)
	}
	return core.PersonaContext{
		PersonaID: s.personaID, DisplayName: s.identity.DisplayName, PlayfulShortName: s.identity.PlayfulShortName,
		GitCommitSHA: s.commitSHA, CanonicalHash: s.hash, ActiveMode: mode,
		ModeLabel: config.Label, StyleDirective: config.StyleDirective,
		AllowedDomains: slices.Clone(config.AllowedDomains), BlockedDomains: slices.Clone(config.BlockedDomains),
		TildeAllowed: config.TildeAllowed, PlayfulAllowed: config.PlayfulSelfAllowed,
		StaticShell:      renderShell(s, "openai", mode, config, s.patchFor("openai"), time.Now().UTC().Format(time.DateOnly), nil),
		ImmutableRuleIDs: ruleIDs, ReadOnlyL0: true,
	}, nil
}

func (c *Compiler) resolveMode(mode core.PersonaMode) (*snapshot, core.PersonaMode, modeConfig, error) {
	s := c.active.Load()
	if s == nil {
		return nil, "", modeConfig{}, fmt.Errorf("load persona snapshot: %w", c.loadErr)
	}
	if mode == "" {
		mode = core.ModeCasualChat
	}
	config, ok := s.modes[mode]
	if !ok {
		return nil, "", modeConfig{}, fmt.Errorf("unknown persona mode %q", mode)
	}
	return s, mode, config, nil
}

func (s *snapshot) patchFor(family string) modelPatch {
	for _, patch := range s.patches {
		if patch.Family == family {
			return patch
		}
	}
	return modelPatch{}
}
