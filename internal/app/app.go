package app

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/dream"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/persona"
	"github.com/vitacore/vitacore/internal/proxy"
	"github.com/vitacore/vitacore/internal/store"
)

// App holds wired runtime dependencies for all pavo commands.
type App struct {
	Cfg       config.Config
	Pool      *pgxpool.Pool
	Defense   memory.Defense
	Embedder  memory.Embedder
	Memory    *memory.Service
	Dream     *dream.Engine
	Persona   *persona.Compiler
	Extractor memory.Extractor
	Worker    *memory.Worker
	Proxy     *proxy.Handler
	MCPHTTP   *mcp.Server
	MCPStdio  *mcp.Server
}

// Options configures App construction.
type Options struct {
	AllowDegradedDB bool
	SkipDB          bool
}

// New initializes PostgreSQL pool (unless SkipDB or unreachable with AllowDegradedDB) and wires all modules.
func New(ctx context.Context, cfg config.Config, opts Options) (*App, error) {
	if cfg.TenantID == "" {
		cfg.TenantID = core.DefaultTenantID
	}

	var pool *pgxpool.Pool
	if !opts.SkipDB {
		p, err := store.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			if !opts.AllowDegradedDB {
				return nil, fmt.Errorf("init db pool: %w", err)
			}
		} else {
			pingTimeout := 2 * time.Second
			if opts.AllowDegradedDB {
				pingTimeout = 150 * time.Millisecond
			}
			pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
			pingErr := p.Ping(pingCtx)
			cancel()
			if pingErr != nil {
				p.Close()
				if !opts.AllowDegradedDB {
					return nil, fmt.Errorf("ping db: %w", pingErr)
				}
			} else {
				pool = p
			}
		}
	}

	embedder := memory.NewHTTPEmbedder(cfg.EmbeddingProvider, cfg.EmbeddingBaseURL, cfg.EmbeddingModel, cfg.EmbeddingAPIKey)
	memSvc := memory.NewService(pool, embedder, cfg.TenantID)
	if cfg.LexicalBackend != "" {
		if err := memSvc.SetLexicalBackend(cfg.LexicalBackend); err != nil {
			if pool != nil {
				pool.Close()
			}
			return nil, fmt.Errorf("configure lexical backend: %w", err)
		}
	}
	compiler := persona.NewCompiler(pool, cfg.PersonaRepoDir, cfg.TenantID)
	extractor := memory.NewLLMExtractor(cfg.ExtractionBaseURL, cfg.ExtractionModel, cfg.ExtractionAPIKey)
	dreamEngine := dream.NewEngine(pool, cfg)
	worker := memory.NewWorkerForTenant(pool, extractor, embedder, cfg.TenantID)
	worker.SetDreamHandler(dreamEngine.RunDreamJob)

	proxyHandler := proxy.NewHandler(proxy.Dependencies{
		Config:    cfg,
		Compiler:  compiler,
		Retriever: memSvc,
		Ingestor:  memSvc,
		Defense:   memory.Defense{},
	})

	mcpHTTP := mcp.NewServer(mcp.Dependencies{
		Config:           cfg,
		Memory:           memSvc,
		Persona:          compiler,
		Governance:       memSvc,
		Dream:            dreamEngine,
		DefaultTrustTier: core.TrustAssistantDerived,
	})
	mcpStdio := mcp.NewServer(mcp.Dependencies{
		Config:           cfg,
		Memory:           memSvc,
		Persona:          compiler,
		Governance:       memSvc,
		Dream:            dreamEngine,
		DefaultTrustTier: core.TrustUserExplicit,
	})

	return &App{
		Cfg:       cfg,
		Pool:      pool,
		Defense:   memory.Defense{},
		Embedder:  embedder,
		Memory:    memSvc,
		Dream:     dreamEngine,
		Persona:   compiler,
		Extractor: extractor,
		Worker:    worker,
		Proxy:     proxyHandler,
		MCPHTTP:   mcpHTTP,
		MCPStdio:  mcpStdio,
	}, nil
}

// Close releases underlying database connections.
func (a *App) Close() {
	if a != nil && a.Pool != nil {
		a.Pool.Close()
	}
}

// HTTPHandler returns the unified HTTP router for Proxy (OpenAI + Anthropic) + MCP 2026 + Stateful Legacy + Health.
func (a *App) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/chat/completions", a.Proxy)
	mux.Handle("/v1/responses", a.Proxy)
	mux.Handle("/anthropic/v1/messages", a.Proxy)
	mux.Handle("/healthz", a.Proxy)
	mcpHandler := a.MCPHTTP.HTTPHandler()
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/mcp/legacy", mcpHandler)
	return mux
}
