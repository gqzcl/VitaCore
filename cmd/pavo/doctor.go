package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/app"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/memory"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Hint   string `json:"hint"`
}

const (
	doctorOK   = "ok"
	doctorWarn = "warn"
	doctorFail = "fail"
)

func newDoctorCmd(loadCfg func() config.Config) *cobra.Command {
	var asJSON, strict bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check VitaCore configuration, dependencies, and recall latency",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := loadCfg()
			ctx := cmd.Context()
			postgres := checkDoctorPostgres(ctx, cfg)
			checks := []doctorCheck{
				checkDoctorConfig(cfg),
				checkDoctorPersona(cfg),
				postgres,
				checkDoctorEmbedding(ctx, cfg),
				checkDoctorGateway(ctx, cfg),
				checkDoctorColdRecall(ctx, cfg, postgres.Status != doctorFail),
			}

			out := cmd.OutOrStdout()
			if asJSON {
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				if err := encoder.Encode(checks); err != nil {
					return err
				}
			} else {
				for _, check := range checks {
					if _, err := fmt.Fprintf(out, "[%-4s] %-12s %s\n", check.Status, check.Name, check.Detail); err != nil {
						return err
					}
					if check.Hint != "" {
						if _, err := fmt.Fprintf(out, "       %s\n", check.Hint); err != nil {
							return err
						}
					}
				}
			}
			if strict {
				for _, check := range checks {
					if check.Status == doctorFail {
						cmd.SilenceUsage = true
						return fmt.Errorf("doctor: %s check failed", check.Name)
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print checks as JSON")
	cmd.Flags().BoolVar(&strict, "strict", false, "Exit nonzero if any check fails")
	return cmd
}

func checkDoctorConfig(cfg config.Config) doctorCheck {
	check := doctorCheck{
		Name:   "config",
		Status: doctorOK,
		Detail: fmt.Sprintf("source=%s tenant=%s default_mode=%q force_work_mode=%t stdio_trust=%q", configSource(cfg), cfg.TenantID, cfg.DefaultMode, cfg.ForceWorkMode, cfg.StdioTrust),
	}
	if cfg.ConfigPath == "" {
		check.Status = doctorWarn
		check.Hint = "Config file search order: $PAVO_CONFIG -> ./.env -> ~/.config/pavo/env (or $XDG_CONFIG_HOME/pavo/env)."
	} else if info, err := os.Stat(cfg.ConfigPath); err != nil || !info.Mode().IsRegular() {
		check.Status = doctorFail
		check.Detail += " (config file is missing or invalid)"
		check.Hint = "Set PAVO_CONFIG to a readable env file."
	}
	if err := validateStdioMode(cfg.DefaultMode); err != nil {
		check.Status = doctorFail
		check.Detail += "; " + err.Error()
		check.Hint = "Set a valid PAVO_DEFAULT_MODE."
	}
	if _, err := parseStdioTrust(cfg.StdioTrust); err != nil {
		check.Status = doctorFail
		check.Detail += "; " + err.Error()
		check.Hint = "Set PAVO_STDIO_TRUST to agent or admin."
	}
	return check
}

func checkDoctorPersona(cfg config.Config) doctorCheck {
	check := doctorCheck{Name: "persona_repo", Status: doctorOK, Detail: cfg.PersonaRepoDir}
	var missing []string
	for _, name := range []string{"persona.ir.yaml", "modes.yaml", "immutable_rules.yaml"} {
		if info, err := os.Stat(filepath.Join(cfg.PersonaRepoDir, name)); err != nil || !info.Mode().IsRegular() {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		check.Status = doctorWarn
		check.Detail += " missing required files: " + strings.Join(missing, ", ")
		check.Hint = "Set PAVO_PERSONA_REPO_DIR to a complete persona repository."
	}
	return check
}

func checkDoctorPostgres(ctx context.Context, cfg config.Config) doctorCheck {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	check := doctorCheck{
		Name: "postgres", Status: doctorFail,
		Detail: "Could not connect to PostgreSQL.",
		Hint:   "Start PostgreSQL and check DATABASE_URL and credentials.",
	}
	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		var serverErr *pgconn.PgError
		if errors.As(err, &serverErr) {
			check.Detail = fmt.Sprintf("PostgreSQL rejected the connection (SQLSTATE %s).", serverErr.Code)
		} else if ctx.Err() != nil {
			check.Detail = "PostgreSQL connection timed out or was cancelled."
		}
		return check
	}
	defer conn.Close(ctx)
	if err := conn.Ping(ctx); err != nil {
		check.Detail = "Connected to PostgreSQL but ping failed."
		return check
	}

	const expectedMigration = 8
	var migration int
	if err := conn.QueryRow(ctx, "SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version").Scan(&migration); err != nil {
		var serverErr *pgconn.PgError
		if !errors.As(err, &serverErr) || serverErr.Code != "42P01" {
			check.Detail = "PostgreSQL is reachable, but goose_db_version could not be read."
			check.Hint = "Check database connectivity and permissions on goose_db_version."
			return check
		}
		// The Goose table does not exist on a fresh database.
		migration = 0
	}
	if migration < expectedMigration {
		return doctorCheck{"postgres", doctorWarn, fmt.Sprintf("Reachable. Goose migration %d, need at least %d.", migration, expectedMigration), "run: make migrate"}
	}
	return doctorCheck{"postgres", doctorOK, fmt.Sprintf("Reachable. Goose migration %d.", migration), ""}
}

func checkDoctorEmbedding(ctx context.Context, cfg config.Config) doctorCheck {
	check := doctorCheck{
		Name: "embedding", Status: doctorWarn,
		Detail: "Embedding unavailable. Semantic recall falls back to lexical retrieval.",
		Hint:   "Start the embedding service or check PAVO_EMBEDDING_BASE_URL and model settings.",
	}
	embedder := memory.NewHTTPEmbedder(cfg.EmbeddingProvider, cfg.EmbeddingBaseURL, cfg.EmbeddingModel, cfg.EmbeddingAPIKey)
	if embedder == nil {
		return check
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	vector, err := embedder.Embed(ctx, "VitaCore doctor probe")
	if err != nil {
		return check
	}
	if len(vector) != cfg.EmbeddingDim {
		check.Detail = fmt.Sprintf("Embedding returned %d dimensions, expected %d. Semantic recall falls back to lexical retrieval.", len(vector), cfg.EmbeddingDim)
		return check
	}
	return doctorCheck{"embedding", doctorOK, fmt.Sprintf("Model %s returned a %d-dimensional vector.", cfg.EmbeddingModel, len(vector)), ""}
}

func checkDoctorGateway(ctx context.Context, cfg config.Config) doctorCheck {
	check := doctorCheck{
		Name: "gateway", Status: doctorWarn,
		Detail: "Gateway /healthz is unreachable.",
		Hint:   "Start pavo serve and set PAVO_URL to enable the fast path for sub-200 ms hook recall.",
	}
	baseURL := strings.TrimSpace(os.Getenv("PAVO_URL"))
	if baseURL == "" {
		host, port, err := net.SplitHostPort(cfg.ListenAddr)
		if err != nil {
			check.Detail = "Invalid gateway listen address."
			return check
		}
		switch host {
		case "", "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		baseURL = "http://" + net.JoinHostPort(host, port)
	}

	endpoint, err := url.JoinPath(baseURL, "healthz")
	if err != nil {
		check.Detail = "Invalid gateway URL."
		return check
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		check.Detail = "Invalid gateway URL."
		return check
	}
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return check
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		check.Detail = fmt.Sprintf("Gateway /healthz returned HTTP %d.", resp.StatusCode)
		return check
	}
	return doctorCheck{"gateway", doctorOK, "Gateway /healthz returned HTTP 200.", ""}
}

func checkDoctorColdRecall(ctx context.Context, cfg config.Config, dbAvailable bool) doctorCheck {
	if !dbAvailable {
		return doctorCheck{"cold_recall", doctorWarn, "Skipped because the PostgreSQL check failed.", "Fix the postgres check and rerun pavo doctor."}
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	application, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		return doctorCheck{"cold_recall", doctorWarn, fmt.Sprintf("Application initialization failed after %d ms.", time.Since(start).Milliseconds()), "Check the config and postgres results, then run pavo recall to diagnose startup."}
	}
	defer application.Close()
	packet, err := application.Memory.Recall(ctx, core.RecallRequest{
		TenantID: cfg.TenantID, QueryText: "VitaCore doctor probe",
		ActiveMode: core.ModeWorkEngineering, HasWorkTools: true,
	})
	elapsed := time.Since(start)
	check := doctorCheck{"cold_recall", doctorOK, fmt.Sprintf("Initialization and recall took %d ms.", elapsed.Milliseconds()), ""}
	if elapsed > 200*time.Millisecond || err != nil || packet.Degraded {
		check.Status = doctorWarn
		check.Hint = "Set PAVO_URL to use the running gateway for hook recall."
		if err != nil || packet.Degraded {
			check.Detail = fmt.Sprintf("Cold recall failed or degraded after %d ms.", elapsed.Milliseconds())
			check.Hint += " Check PostgreSQL migrations and embedding availability."
		}
	}
	return check
}
