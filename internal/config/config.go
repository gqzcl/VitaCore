package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration loaded from environment variables (and optional .env fallback).
type Config struct {
	PostgresDB              string
	PostgresUser            string
	PostgresPassword        string
	PostgresPort            string
	DatabaseURL             string
	TenantID                string
	ListenAddr              string
	MemoryAPIKey            string
	AdminAPIKey             string
	ForceWorkMode           bool
	PersonaRepoDir          string
	LexicalBackend          string
	EmbeddingProvider       string
	EmbeddingBaseURL        string
	EmbeddingModel          string
	EmbeddingDim            int
	EmbeddingAPIKey         string
	ExtractionBaseURL        string
	ExtractionModel          string
	ExtractionAPIKey         string
	DreamBaseURL             string
	DreamModel               string
	DreamAPIKey              string
	DreamCron                string
	UpstreamOpenAIBaseURL    string
	UpstreamAnthropicBaseURL string
	DefaultOpenAIStoreFalse  bool
	RecallTimeoutMS          int
	MinOutputTokens          int
	AllowedOrigins           []string
}

// Load reads Config from environment variables, falling back to .env only for keys not already set.
func Load() Config {
	envFile := readDotEnv(".env")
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
	storeFalse := strings.EqualFold(get("PAVO_DEFAULT_OPENAI_STORE_FALSE", "true"), "true")
	forceWorkMode := strings.EqualFold(get("PAVO_FORCE_WORK_MODE", "false"), "true")

	originsRaw := get("PAVO_ALLOWED_ORIGINS", "http://localhost,https://localhost,http://127.0.0.1,https://127.0.0.1")
	var origins []string
	for _, part := range strings.Split(originsRaw, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			origins = append(origins, p)
		}
	}

	return Config{
		PostgresDB:              pgDB,
		PostgresUser:            pgUser,
		PostgresPassword:        pgPass,
		PostgresPort:            pgPort,
		DatabaseURL:             dbURL,
		TenantID:                get("PAVO_TENANT_ID", "default"),
		ListenAddr:              get("PAVO_LISTEN_ADDR", "127.0.0.1:8080"),
		MemoryAPIKey:            getOptional("PAVO_MEMORY_API_KEY", ""),
		AdminAPIKey:             getOptional("PAVO_ADMIN_API_KEY", ""),
		ForceWorkMode:           forceWorkMode,
		PersonaRepoDir:          get("PAVO_PERSONA_REPO_DIR", "./persona-repo"),
		LexicalBackend:          get("PAVO_LEXICAL_BACKEND", "fts_simple_trgm"),
		EmbeddingProvider:       embeddingProvider,
		EmbeddingBaseURL:        getOptional("PAVO_EMBEDDING_BASE_URL", embeddingBaseURL),
		EmbeddingModel:          get("PAVO_EMBEDDING_MODEL", embeddingModel),
		EmbeddingDim:            embedDim,
		EmbeddingAPIKey:         getOptional("PAVO_EMBEDDING_API_KEY", ""),
		ExtractionBaseURL:        get("PAVO_EXTRACTION_BASE_URL", ""),
		ExtractionModel:          get("PAVO_EXTRACTION_MODEL", "deepseek-chat"),
		ExtractionAPIKey:         getOptional("PAVO_EXTRACTION_API_KEY", ""),
		DreamBaseURL:             get("PAVO_DREAM_BASE_URL", ""),
		DreamModel:               get("PAVO_DREAM_MODEL", "claude-sonnet-4-5"),
		DreamAPIKey:              getOptional("PAVO_DREAM_API_KEY", ""),
		DreamCron:                get("PAVO_DREAM_CRON", "0 3 * * *"),
		UpstreamOpenAIBaseURL:    get("PAVO_UPSTREAM_OPENAI_BASE_URL", "https://api.openai.com"),
		UpstreamAnthropicBaseURL: get("PAVO_UPSTREAM_ANTHROPIC_BASE_URL", "https://api.anthropic.com"),
		DefaultOpenAIStoreFalse:  storeFalse,
		RecallTimeoutMS:          recallMS,
		MinOutputTokens:          minOutTokens,
		AllowedOrigins:           origins,
	}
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
