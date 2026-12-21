package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/dream"
	"github.com/vitacore/vitacore/internal/internalapi"
	"github.com/vitacore/vitacore/internal/kb"
	"github.com/vitacore/vitacore/internal/mcp"
	"github.com/vitacore/vitacore/internal/mcpaudit"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/oauth"
	"github.com/vitacore/vitacore/internal/persona"
	"github.com/vitacore/vitacore/internal/store"
	"github.com/vitacore/vitacore/internal/vault"
	"github.com/vitacore/vitacore/internal/vfs"
	"github.com/vitacore/vitacore/web"
)

// App holds wired runtime dependencies for all pavo commands.
type App struct {
	Cfg         config.Config
	Pool        *pgxpool.Pool
	Defense     memory.Defense
	Embedder    memory.Embedder
	Memory      *memory.Service
	KB          *kb.Service
	VFS         *vfs.Service
	Dream       *dream.Engine
	Persona     *persona.Compiler
	Extractor   memory.Extractor
	Worker      *memory.Worker
	MCPHTTP     *mcp.Server
	MCPStdio    *mcp.Server
	MCPAudit    *mcpaudit.Logger
	InternalAPI *internalapi.Handler
	DegradedDB  bool
	DBInitError string
}

// Options configures App construction.
type Options struct {
	AllowDegradedDB bool
	SkipDB          bool
	StdioTrustTier  core.TrustTier
}

// New initializes PostgreSQL pool (unless SkipDB or unreachable with AllowDegradedDB) and wires all modules.
func New(ctx context.Context, cfg config.Config, opts Options) (*App, error) {
	if cfg.TenantID == "" {
		cfg.TenantID = core.DefaultTenantID
	}
	if cfg.EmbeddingDim != 0 && cfg.EmbeddingDim != 1024 {
		return nil, fmt.Errorf("unsupported PAVO_EMBEDDING_DIM=%d: database halfvec HNSW indexes currently require 1024 dimensions", cfg.EmbeddingDim)
	}

	var (
		pool       *pgxpool.Pool
		degradedDB bool
		dbInitErr  string
	)
	if !opts.SkipDB {
		p, err := store.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			if !opts.AllowDegradedDB {
				return nil, fmt.Errorf("init db pool: %w", err)
			}
			degradedDB = true
			dbInitErr = err.Error()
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
				degradedDB = true
				dbInitErr = pingErr.Error()
			} else {
				pool = p
			}
		}
	}

	embedder := memory.NewHTTPEmbedder(cfg.EmbeddingProvider, cfg.EmbeddingBaseURL, cfg.EmbeddingModel, cfg.EmbeddingAPIKey)
	memSvc := memory.NewService(pool, embedder, cfg.TenantID)
	kbSvc := kb.NewService(pool, embedder, cfg.TenantID)
	vfsSvc := vfs.NewService(pool, kbSvc, cfg.TenantID)
	if cfg.LexicalBackend != "" {
		if err := memSvc.SetLexicalBackend(cfg.LexicalBackend); err != nil {
			if pool != nil {
				pool.Close()
			}
			return nil, fmt.Errorf("configure lexical backend: %w", err)
		}
	}
	compiler := persona.NewCompiler(pool, cfg.PersonaRepoDir, cfg.TenantID)
	extractor := &runtimeExtractor{pool: pool, cfg: cfg}
	extractor.read = extractor.background(compiler, memSvc, kbSvc)
	worker := memory.NewWorkerForTenant(pool, extractor, embedder, cfg.TenantID)
	var dreamEngine *dream.Engine
	var dreamService core.DreamService
	if pool != nil {
		dreamEngine = dream.NewEngine(pool, cfg)
		dreamEngine.SetLLMConfigLoader(func(ctx context.Context) (dream.LLMConfig, error) {
			s, _, err := extractor.load(ctx)
			if err != nil {
				return dream.LLMConfig{}, err
			}
			return dream.LLMConfig{
				Background: extractor.read,
				Enabled:    s.Enabled,
				BaseURL:    s.BaseURL,
				Model:      s.Model,
				APIKey:     s.Key,
			}, nil
		})
		if embedder != nil {
			dreamEngine.SetEmbedder(embedder, cfg.EmbeddingModel)
		}
		dreamService = dreamEngine
		worker.SetDreamHandler(dreamEngine.RunDreamJob)
		err := worker.SetDreamCron(cfg.DreamCron, func(ctx context.Context, tenantID string) error {
			// Workers firing in the same minute must enqueue the same run window.
			to := time.Now().UTC().Truncate(time.Minute)
			_, err := dreamEngine.TriggerAsync(ctx, core.DreamTriggerRequest{TenantID: tenantID, To: &to})
			return err
		})
		if err != nil {
			pool.Close()
			return nil, fmt.Errorf("configure dream cron: %w", err)
		}
	}

	mcpAudit := mcpaudit.New(mcp.AuditOptionsFromConfig(cfg))
	mcpHTTP := mcp.NewServer(mcp.Dependencies{
		Config:           cfg,
		Pool:             pool,
		Memory:           memSvc,
		Persona:          compiler,
		Governance:       memSvc,
		Dream:            dreamService,
		KnowledgeBase:    kbSvc,
		Explorer:         vfsSvc,
		Audit:            mcpAudit,
		DefaultTrustTier: core.TrustAssistantDerived,
	})
	stdioTier := opts.StdioTrustTier
	if stdioTier == "" {
		switch strings.ToLower(strings.TrimSpace(cfg.StdioTrust)) {
		case "admin":
			stdioTier = core.TrustUserExplicit
		default:
			stdioTier = core.TrustAssistantDerived
		}
	}
	mcpStdio := mcp.NewServer(mcp.Dependencies{
		Config:           cfg,
		Pool:             pool,
		Memory:           memSvc,
		Persona:          compiler,
		Governance:       memSvc,
		Dream:            dreamService,
		KnowledgeBase:    kbSvc,
		Explorer:         vfsSvc,
		Audit:            mcpAudit,
		DefaultTrustTier: stdioTier,
	})
	if rt := mcpHTTP.RuntimeDefaultMode(); rt != "" {
		_ = compiler.SetActiveDefaultMode(rt)
		mcpStdio.SyncRuntimeDefaultMode(rt)
	}
	internalHandler := internalapi.NewHandler(internalapi.Dependencies{
		Config:           cfg,
		Retriever:        memSvc,
		Ingestor:         memSvc,
		Defense:          memory.Defense{},
		Persona:          compiler,
		DefaultTrustTier: core.TrustAssistantDerived,
	})

	return &App{
		Cfg:         cfg,
		Pool:        pool,
		Defense:     memory.Defense{},
		Embedder:    embedder,
		Memory:      memSvc,
		KB:          kbSvc,
		VFS:         vfsSvc,
		Dream:       dreamEngine,
		Persona:     compiler,
		Extractor:   extractor,
		Worker:      worker,
		MCPHTTP:     mcpHTTP,
		MCPStdio:    mcpStdio,
		MCPAudit:    mcpAudit,
		InternalAPI: internalHandler,
		DegradedDB:  degradedDB,
		DBInitError: dbInitErr,
	}, nil
}

// Close releases underlying audit writer and database connections.
func (a *App) Close() {
	if a == nil {
		return
	}
	if a.MCPAudit != nil {
		_ = a.MCPAudit.Close()
	}
	if a.Pool != nil {
		a.Pool.Close()
	}
}

// HTTPHandler routes MCP, health check, internal API, vault, and admin console.
func (a *App) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/vault/", vault.New(a.Pool, a.Cfg.TenantID, a.Cfg.OAuthIssuer, a.Cfg.AdminAPIKey))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
	mcpHandler := a.MCPHTTP.HTTPHandler()
	mux.Handle("/mcp", oauth.Mount(mux, a.Cfg, a.Pool, mcpHandler))
	mux.Handle("/mcp/legacy", mcpHandler)
	if a.InternalAPI != nil {
		mux.HandleFunc("POST /internal/masks/context", a.maskRequest)
		mux.HandleFunc("POST /internal/masks/ingest", a.maskRequest)
		mux.Handle("/internal/recall", a.InternalAPI)
		mux.Handle("/internal/ingest", a.InternalAPI)
	}
	mux.Handle("/admin/api/", a.adminAPIHandler())
	mux.Handle("/admin/", http.StripPrefix("/admin", adminHandler(web.AdminHandler())))
	return accessConsole(mux, a.Cfg, accessVerifier(a.Cfg))
}

func adminHandler(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("X-Frame-Options", "DENY")
		headers.Set("Referrer-Policy", "no-referrer")
		headers.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			headers.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if files == nil {
			http.Error(w, "admin console unavailable: run make build-web or set PAVO_WEB_DIST_DIR", http.StatusNotFound)
			return
		}

		requestPath := r.URL.Path
		switch {
		case requestPath == "/" || requestPath == "/index.html":
			serveAdminIndex(files, w, r)
		case strings.HasPrefix(requestPath, "/assets/") || path.Ext(strings.TrimSuffix(requestPath, "/")) != "":
			files.ServeHTTP(w, r)
		default:
			fallback := &adminFallbackWriter{ResponseWriter: w}
			files.ServeHTTP(fallback, r)
			if fallback.notFound {
				headers.Del("Content-Type")
				serveAdminIndex(files, w, r)
			}
		}
	})
}

func serveAdminIndex(files http.Handler, w http.ResponseWriter, r *http.Request) {
	request := r.Clone(r.Context())
	request.URL.Path = "/"
	request.URL.RawPath = ""
	w.Header().Set("Cache-Control", "no-store")
	files.ServeHTTP(w, request)
}

type adminFallbackWriter struct {
	http.ResponseWriter
	notFound bool
}

func (w *adminFallbackWriter) WriteHeader(status int) {
	w.notFound = status == http.StatusNotFound
	if !w.notFound {
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *adminFallbackWriter) Write(body []byte) (int, error) {
	if w.notFound {
		return len(body), nil
	}
	return w.ResponseWriter.Write(body)
}
