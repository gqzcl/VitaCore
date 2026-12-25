package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds runtime configuration loaded from environment variables (and optional .env fallback).
type Config struct {
	ConfigPath               string
	CodexProjectRoot         string
	PostgresDB               string
	PostgresUser             string
	PostgresPassword         string
	PostgresPort             string
	DatabaseURL              string
	TenantID                 string
	DefaultMode              string
	StdioTrust               string
	ListenAddr               string
	AccessTeam               string
	AccessAudience           string
	AccessOrigin             string
	OAuthIssuer              string
	OAuthRedirects           string
	MemoryAPIKey             string
	AdminAPIKey              string
	ForceWorkMode            bool
	PersonaRepoDir           string
	SkillsDir                string
	SourceProject            string
	CodeGraphDir             string
	GraphOAuthClientID       string
	GraphOAuthProject        string
	MCPAuditPath             string
	MCPAuditMaxSizeMB        int
	MCPAuditMaxBackups       int
	MCPAuditNoBackups        bool
	LexicalBackend           string
	EmbeddingProvider        string
	EmbeddingBaseURL         string
	EmbeddingModel           string
	EmbeddingDim             int
	EmbeddingAPIKey          string
	ExtractionBaseURL        string
	ExtractionModel          string
	ExtractionAPIKey         string
	DreamCron       string
	DailyDreamTasks bool
	PersonalDreamTasks bool
	RecallTimeoutMS int
	MinOutputTokens          int
	AllowedOrigins           []string
}

// Load reads Config from environment variables, falling back to $PAVO_CONFIG, ./.env, or ~/.config/pavo/env.
func Load() Config {
	configPath := resolveConfigPath()
	envFile := map[string]string{}
	if configPath != "" {
		envFile = readDotEnv(configPath)
	}
	get := func(key, def string) string {
		if v, ok := os.LookupEnv(key); ok && v != "" {
			return v
		}
		if v, ok := envFile[key]; ok && v != "" {
			return v
		}
		return def
	}
	getOptional := func(key, def string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		if v, ok := envFile[key]; ok {
			return v
		}
		return def
	}

	pgDB := get("POSTGRES_DB", "vitacore")
	pgUser := get("POSTGRES_USER", "pavo_app")
	pgPass := get("POSTGRES_PASSWORD", "change_me_strong_password")
	pgPort := get("POSTGRES_PORT", "5432")
	dbURL := get("DATABASE_URL", "")
	if dbURL == "" {
		dbURL = "postgres://" + pgUser + ":" + pgPass + "@127.0.0.1:" + pgPort + "/" + pgDB + "?sslmode=disable"
	}

	embeddingProvider := get("PAVO_EMBEDDING_PROVIDER", "openai_compatible")
	embeddingBaseURL, embeddingModel := "http://127.0.0.1:11435/v1", "bge-m3-int8"
	if embeddingProvider == "ollama" {
		embeddingBaseURL, embeddingModel = "http://127.0.0.1:11434", "bge-m3"
	}
	embedDim, _ := strconv.Atoi(get("PAVO_EMBEDDING_DIM", "1024"))
	if embedDim <= 0 {
		embedDim = 1024
	}
	recallMS, _ := strconv.Atoi(get("PAVO_RECALL_TIMEOUT_MS", "200"))
	if recallMS <= 0 {
		recallMS = 200
	}
	minOutTokens, _ := strconv.Atoi(get("PAVO_MIN_OUTPUT_TOKENS", "4096"))
	if minOutTokens < 4096 {
		minOutTokens = 4096
	}
	forceWorkMode := strings.EqualFold(get("PAVO_FORCE_WORK_MODE", "false"), "true")

	personaDir := get("PAVO_PERSONA_REPO_DIR", "./persona-repo")
	if envPersona, ok := os.LookupEnv("PAVO_PERSONA_REPO_DIR"); (!ok || strings.TrimSpace(envPersona) == "") &&
		personaDir != "" && !filepath.IsAbs(personaDir) && configPath != "" {
		if dir := filepath.Dir(configPath); dir != "" && dir != "." {
			personaDir = filepath.Clean(filepath.Join(dir, personaDir))
		}
	}

	skillsDir := strings.TrimSpace(get("PAVO_SKILLS_DIR", ""))
	if envSkills, ok := os.LookupEnv("PAVO_SKILLS_DIR"); (!ok || strings.TrimSpace(envSkills) == "") &&
		skillsDir != "" && !filepath.IsAbs(skillsDir) && configPath != "" {
		if dir := filepath.Dir(configPath); dir != "" && dir != "." {
			skillsDir = filepath.Clean(filepath.Join(dir, skillsDir))
		}
	}

	// An explicitly empty environment value opts this process out even
	// when the shared configuration enables audit.
	mcpAuditPath := strings.TrimSpace(getOptional("PAVO_MCP_AUDIT_PATH", ""))
	if _, ok := os.LookupEnv("PAVO_MCP_AUDIT_PATH"); !ok &&
		mcpAuditPath != "" && !filepath.IsAbs(mcpAuditPath) && configPath != "" {
		if dir := filepath.Dir(configPath); dir != "" && dir != "." {
			trailingSep := strings.HasSuffix(mcpAuditPath, "/") || strings.HasSuffix(mcpAuditPath, string(filepath.Separator))
			mcpAuditPath = filepath.Clean(filepath.Join(dir, mcpAuditPath))
			if trailingSep && !strings.HasSuffix(mcpAuditPath, string(filepath.Separator)) {
				mcpAuditPath += string(filepath.Separator)
			}
		}
	}
	mcpAuditMaxSizeMB, err := strconv.Atoi(strings.TrimSpace(get("PAVO_MCP_AUDIT_MAX_SIZE_MB", "10")))
	if err != nil || mcpAuditMaxSizeMB <= 0 {
		mcpAuditMaxSizeMB = 10
	}
	mcpAuditMaxBackups, err := strconv.Atoi(strings.TrimSpace(get("PAVO_MCP_AUDIT_MAX_BACKUPS", "5")))
	if err != nil || mcpAuditMaxBackups < 0 {
		mcpAuditMaxBackups = 5
	}
	mcpAuditNoBackups := mcpAuditMaxBackups == 0

	stdioTrust := strings.ToLower(strings.TrimSpace(get("PAVO_STDIO_TRUST", "agent")))
	if stdioTrust == "" {
		stdioTrust = "agent"
	}

	originsRaw := get("PAVO_ALLOWED_ORIGINS", "http://localhost,https://localhost,http://127.0.0.1,https://127.0.0.1")
	var origins []string
	for _, part := range strings.Split(originsRaw, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			origins = append(origins, p)
		}
	}

	return Config{
		ConfigPath:               configPath,
		CodexProjectRoot:         get("PAVO_CODEX_PROJECT_ROOT", ""),
		PostgresDB:               pgDB,
		PostgresUser:             pgUser,
		PostgresPassword:         pgPass,
		PostgresPort:             pgPort,
		DatabaseURL:              dbURL,
		TenantID:                 get("PAVO_TENANT_ID", "default"),
		DefaultMode:              strings.ToLower(strings.TrimSpace(get("PAVO_DEFAULT_MODE", ""))),
		StdioTrust:               stdioTrust,
		ListenAddr:               get("PAVO_LISTEN_ADDR", "127.0.0.1:8080"),
		AccessTeam:               getOptional("PAVO_ACCESS_TEAM", ""),
		AccessAudience:           getOptional("PAVO_ACCESS_AUDIENCE", ""),
		AccessOrigin:             getOptional("PAVO_ACCESS_ORIGIN", ""),
		OAuthIssuer:              strings.TrimSuffix(getOptional("PAVO_OAUTH_ISSUER", ""), "/"),
		OAuthRedirects:           getOptional("PAVO_OAUTH_REDIRECT_URIS", ""),
		MemoryAPIKey:             getOptional("PAVO_MEMORY_API_KEY", ""),
		AdminAPIKey:              getOptional("PAVO_ADMIN_API_KEY", ""),
		ForceWorkMode:            forceWorkMode,
		PersonaRepoDir:           personaDir,
		SkillsDir:                skillsDir,
		SourceProject:            getOptional("PAVO_SOURCE_PROJECT", ""),
		CodeGraphDir:             getOptional("PAVO_CODEGRAPH_DIR", ""),
		GraphOAuthClientID:       getOptional("PAVO_CODEGRAPH_OAUTH_CLIENT_ID", ""),
		GraphOAuthProject:        getOptional("PAVO_CODEGRAPH_OAUTH_PROJECT", ""),
		MCPAuditPath:             mcpAuditPath,
		MCPAuditMaxSizeMB:        mcpAuditMaxSizeMB,
		MCPAuditMaxBackups:       mcpAuditMaxBackups,
		MCPAuditNoBackups:        mcpAuditNoBackups,
		LexicalBackend:           get("PAVO_LEXICAL_BACKEND", "fts_simple_trgm"),
		EmbeddingProvider:        embeddingProvider,
		EmbeddingBaseURL:         getOptional("PAVO_EMBEDDING_BASE_URL", embeddingBaseURL),
		EmbeddingModel:           get("PAVO_EMBEDDING_MODEL", embeddingModel),
		EmbeddingDim:             embedDim,
		EmbeddingAPIKey:          getOptional("PAVO_EMBEDDING_API_KEY", ""),
		ExtractionBaseURL:        get("PAVO_EXTRACTION_BASE_URL", ""),
		ExtractionModel:          get("PAVO_EXTRACTION_MODEL", "deepseek-flash"),
		ExtractionAPIKey:         getOptional("PAVO_EXTRACTION_API_KEY", ""),
		DreamCron:       get("PAVO_DREAM_CRON", "0 3 * * *"),
		PersonalDreamTasks: strings.EqualFold(get("PAVO_PERSONAL_DREAM_TASKS", "false"), "true"),
		DailyDreamTasks: strings.EqualFold(get("PAVO_DAILY_DREAM_TASKS", "false"), "true"),
		RecallTimeoutMS: recallMS,
		MinOutputTokens:          minOutTokens,
		AllowedOrigins:           origins,
	}
}

func resolveConfigPath() string {
	if explicit := strings.TrimSpace(os.Getenv("PAVO_CONFIG")); explicit != "" {
		return explicit
	}
	if info, err := os.Stat(".env"); err == nil && !info.IsDir() {
		return ".env"
	}
	var globalPath string
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		globalPath = filepath.Join(xdg, "pavo", "env")
	} else if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		globalPath = filepath.Join(home, ".config", "pavo", "env")
	}
	if globalPath != "" {
		if info, err := os.Stat(globalPath); err == nil && !info.IsDir() {
			return globalPath
		}
	}
	return ""
}

func readDotEnv(path string) map[string]string {
	out := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		if i := strings.Index(v, " #"); i >= 0 && !strings.HasPrefix(v, "\"") && !strings.HasPrefix(v, "'") {
			v = strings.TrimSpace(v[:i])
		}
		v = strings.Trim(v, `"'`)
		out[k] = v
	}
	return out
}
