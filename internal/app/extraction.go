package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/memory"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

const extractionKey = "extraction.v1"

type extractionSettings struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Key     string `json:"api_key"`
}

type extractionView struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	HasKey  bool   `json:"has_key"`
	Source  string `json:"source"`
}

func (s extractionSettings) view(source string) extractionView {
	return extractionView{s.Enabled, s.BaseURL, s.Model, s.Key != "", source}
}

// AAD and a purpose-specific key bind the entire endpoint/key pair to its tenant.
// Only the gateway and worker require the same high-entropy administrator secret.
func extractionCipher(cfg config.Config) (cipher.AEAD, error) {
	if cfg.AdminAPIKey == "" {
		return nil, errors.New("admin key required")
	}
	h := hmac.New(sha256.New, []byte(cfg.AdminAPIKey))
	h.Write([]byte("vitacore/" + extractionKey))
	block, err := aes.NewCipher(h.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

type runtimeExtractor struct {
	read memory.BackgroundReader
	cfg  config.Config
	pool *pgxpool.Pool
}

func (e *runtimeExtractor) load(ctx context.Context) (extractionSettings, string, error) {
	var s extractionSettings
	if e.pool != nil {
		row, err := sqlcgen.New(e.pool).GetRuntimeSetting(ctx, sqlcgen.GetRuntimeSettingParams{TenantID: e.cfg.TenantID, SettingKey: extractionKey})
		if err == nil {
			aead, err := extractionCipher(e.cfg)
			if err != nil {
				return s, "locked", err
			}
			b, err := base64.StdEncoding.DecodeString(row.SettingValue)
			if err != nil {
				return s, "locked", err
			}
			raw, err := aead.Open(nil, nil, b, []byte(e.cfg.TenantID))
			if err != nil {
				return s, "locked", err
			}
			if err = json.Unmarshal(raw, &s); err != nil {
				return extractionSettings{}, "locked", err
			}
			return s, "database", nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return s, "", err
		}
	}
	s = extractionSettings{e.cfg.ExtractionAPIKey != "" && e.cfg.ExtractionBaseURL != "", strings.TrimRight(e.cfg.ExtractionBaseURL, "/"), e.cfg.ExtractionModel, e.cfg.ExtractionAPIKey}
	return s, "environment", nil
}

func (e *runtimeExtractor) save(ctx context.Context, s extractionSettings) error {
	aead, err := extractionCipher(e.cfg)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	sealed := aead.Seal(nil, nil, raw, []byte(e.cfg.TenantID))
	_, err = sqlcgen.New(e.pool).UpsertRuntimeSetting(ctx, sqlcgen.UpsertRuntimeSettingParams{TenantID: e.cfg.TenantID, SettingKey: extractionKey, SettingValue: base64.StdEncoding.EncodeToString(sealed)})
	return err
}

// Resolve at extraction time: gateway and worker are independent processes.
// Never resurrect an environment key when a saved override is unavailable.
func (e *runtimeExtractor) Extract(ctx context.Context, turns []sqlcgen.ConversationTurn) (memory.ExtractedBatch, error) {
	s, _, err := e.load(ctx)
	if err != nil {
		slog.Warn("extraction settings unavailable, using local rules")
	}
	if err != nil || !s.Enabled {
		return (memory.RuleBasedExtractor{}).Extract(ctx, turns)
	}
	llm := memory.NewLLMExtractor(s.BaseURL, s.Model, s.Key)
	llm.Background = e.read
	return llm.Extract(ctx, turns)
}

func (e *runtimeExtractor) ReviewOutcome(ctx context.Context, input memory.OutcomeInput) (memory.OutcomeReview, error) {
	s, _, err := e.load(ctx)
	if err != nil || !s.Enabled {
		return memory.OutcomeReview{}, err
	}
	llm := memory.NewLLMExtractor(s.BaseURL, s.Model, s.Key)
	llm.Background = e.read
	return llm.ReviewOutcome(ctx, input)
}

type extractionEdit struct {
	extractionSettings
	Clear bool `json:"clear_key"`
}

func (edit extractionEdit) resolve(old extractionSettings, test bool) (extractionSettings, error) {
	s := edit.extractionSettings
	s.Model = strings.TrimSpace(s.Model)
	s.BaseURL = strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	s.Key = strings.TrimSpace(s.Key)
	if edit.Clear && (s.Key != "" || test || s.Enabled) {
		return s, errors.New("清除密钥时请切回本地规则")
	}
	if !edit.Clear && s.Key == "" && old.Key != "" {
		if s.BaseURL != old.BaseURL {
			return s, errors.New("更换接口地址后，请重新输入对应密钥")
		}
		s.Key = old.Key
	}
	if len(s.Model) > 180 || len(s.BaseURL) > 1024 || len(s.Key) > 8192 || strings.ContainsAny(s.Model+s.Key+s.BaseURL, " \r\n\t") {
		return s, errors.New("配置过长或含空白字符")
	}
	if s.BaseURL != "" {
		u, err := url.Parse(s.BaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Opaque != "" {
			return s, errors.New("请填写不含凭据、参数或片段的接口地址")
		}
		loop := net.ParseIP(u.Hostname()).IsLoopback() || strings.EqualFold(u.Hostname(), "localhost")
		if u.Scheme != "https" && !(loop && u.Scheme == "http") {
			return s, errors.New("远程服务请使用 HTTPS，本机回环地址可使用 HTTP")
		}
	}
	if test || s.Enabled {
		if s.BaseURL == "" || s.Model == "" || s.Key == "" {
			return s, errors.New("请填写接口地址、模型 ID 和抽取密钥")
		}
	}
	return s, nil
}

func (a *App) handleExtraction(w http.ResponseWriter, r *http.Request) {
	if a.Cfg.AdminAPIKey == "" {
		writeAdminError(w, 403, "请先设置管理员密钥")
		return
	}
	if a.Pool == nil {
		writeAdminError(w, 503, "数据库不可用")
		return
	}
	test := r.URL.Path == "/admin/api/extraction/test"
	ctx := r.Context()
	e := runtimeExtractor{cfg: a.Cfg, pool: a.Pool}
	old, source, err := e.load(ctx)
	if err != nil && source != "locked" {
		writeAdminError(w, 503, "无法读取抽取设置")
		return
	}
	if r.Method == "GET" && !test {
		writeAdminJSON(w, 200, old.view(source))
		return
	}
	if r.Method != "PUT" {
		writeAdminError(w, 405, "method not allowed")
		return
	}
	var edit extractionEdit
	if decodeAdminJSON(w, r, &edit) != nil {
		writeAdminError(w, 400, "无效的抽取设置")
		return
	}
	s, err := edit.resolve(old, test)
	if err != nil {
		writeAdminError(w, 400, err.Error())
		return
	}
	if test {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		start := time.Now()
		if err := memory.NewLLMExtractor(s.BaseURL, s.Model, s.Key).TestExtraction(ctx); err != nil {
			writeAdminError(w, 502, err.Error())
			return
		}
		writeAdminJSON(w, 200, map[string]any{"ok": true, "latency_ms": time.Since(start).Milliseconds()})
		return
	}
	if err := e.save(ctx, s); err != nil {
		writeAdminError(w, 500, "保存失败，请检查数据库与管理员密钥")
		return
	}
	writeAdminJSON(w, 200, s.view("database"))
}
