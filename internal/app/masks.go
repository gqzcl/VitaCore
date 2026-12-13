package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/internalapi"
)

type maskProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Style   string `json:"style"`
	Enabled bool   `json:"enabled"`
	Capture bool   `json:"capture"`
	Dream   bool   `json:"dream"`
}

type maskConfig struct {
	Revision string            `json:"revision"`
	Masks    []maskProfile     `json:"masks"`
	Bindings map[string]string `json:"bindings"`
}

var maskID = regexp.MustCompile("^[a-z][a-z0-9_-]{1,31}$")
var qqNumber = regexp.MustCompile("^[1-9][0-9]{4,19}$")

func defaultMasks() maskConfig {
	return maskConfig{
		Revision: "initial",
		Masks: []maskProfile{
			{ID: "vita", Name: "薇塔", Style: "保持薇塔本来的表达，熟人可以叫我小薇。", Enabled: true},
			{ID: "dafeiyu", Name: "大肥鱼", Style: "我是大肥鱼，蓝色长卷发、鲸耳，穿蓝白女仆装。和主人说话亲昵、俏皮，有点害羞，喜欢用自然的短消息。", Enabled: true},
			{ID: "hakimi", Name: "哈基米", Style: "我是哈基米，也叫基米喵。一只懒洋洋又机灵的猫，说话直爽简短，偶尔带个喵。遇到正事就认真起来。", Enabled: true},
		},
		Bindings: map[string]string{"aurabot": "dafeiyu", "hakimipara": "hakimi"},
	}
}

func (cfg maskConfig) valid(previous maskConfig) bool {
	if len(cfg.Masks) > 64 || len(cfg.Bindings) != 2 {
		return false
	}
	ids := map[string]bool{}
	for _, mask := range cfg.Masks {
		if !maskID.MatchString(mask.ID) || ids[mask.ID] || strings.TrimSpace(mask.Name) == "" || strings.TrimSpace(mask.Style) == "" ||
			utf8.RuneCountInString(mask.Name) > 48 || utf8.RuneCountInString(mask.Style) > 2000 || strings.ContainsAny(mask.Name, "\r\n") {
			return false
		}
		ids[mask.ID] = true
	}
	for _, old := range previous.Masks {
		if !ids[old.ID] {
			return false
		}
	}
	return ids[cfg.Bindings["aurabot"]] && ids[cfg.Bindings["hakimipara"]]
}

func (a *App) readMasks(ctx context.Context) (maskConfig, error) {
	var data string
	err := a.Pool.QueryRow(ctx, "SELECT setting_value FROM runtime_settings WHERE tenant_id=$1 AND setting_key='masks.v1'", a.Cfg.TenantID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultMasks(), nil
	}
	var cfg maskConfig
	if err != nil {
		return cfg, err
	}
	if json.Unmarshal([]byte(data), &cfg) != nil || !cfg.valid(defaultMasks()) {
		return cfg, errors.New("invalid mask config")
	}
	return cfg, nil
}

func (a *App) adminMasks(w http.ResponseWriter, r *http.Request) {
	current, err := a.readMasks(r.Context())
	if err != nil {
		writeAdminError(w, 503, "假面配置不可用")
		return
	}
	if r.Method == http.MethodGet {
		writeAdminJSON(w, 200, current)
		return
	}
	if r.Method != http.MethodPut {
		writeAdminError(w, 405, "GET / PUT")
		return
	}
	var next maskConfig
	if decodeAdminJSON(w, r, &next) != nil || !next.valid(current) {
		writeAdminError(w, 400, "请检查假面名称、标识、描述及绑定；已有标识不能删除")
		return
	}
	if next.Revision != current.Revision {
		writeAdminError(w, 409, "假面已更新，请刷新")
		return
	}
	next.Revision = uuid.NewString()
	data, err := json.Marshal(next)
	if err != nil {
		writeAdminError(w, 400, "无效配置")
		return
	}
	result, err := a.Pool.Exec(r.Context(), `INSERT INTO runtime_settings (tenant_id,setting_key,setting_value)
        VALUES ($1,'masks.v1',$2) ON CONFLICT (tenant_id,setting_key) DO UPDATE
        SET setting_value=EXCLUDED.setting_value,updated_at=now()
        WHERE runtime_settings.setting_value::jsonb->>'revision'=$3`, a.Cfg.TenantID, string(data), current.Revision)
	if err != nil {
		writeAdminError(w, 503, "假面配置保存失败")
		return
	}
	if result.RowsAffected() != 1 {
		writeAdminError(w, 409, "假面已更新，请刷新")
		return
	}
	writeAdminJSON(w, 200, next)
}

type maskInput struct {
	Account  string `json:"account"`
	Peer     string `json:"peer"`
	Query    string `json:"query"`
	MaskID   string `json:"mask_id"`
	Revision string `json:"revision"`
	EventID  string `json:"event_id"`
	User     string `json:"user_text"`
	Answer   string `json:"assistant_text"`
}

func maskDigest(values ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(values, "\x00"))))
}

func maskClient(auth, account, peer string) string {
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || len(token) < 32 || len(token) > 256 || !qqNumber.MatchString(account) || !qqNumber.MatchString(peer) || account == peer {
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	owner, err := os.ReadFile(filepath.Join(dir, "vitacore-masks", "owner.binding"))
	if err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(string(owner))), []byte(maskDigest("vita.qq.owner.v1", peer))) != 1 {
		return ""
	}
	for _, client := range []string{"aurabot", "hakimipara"} {
		pin, err := os.ReadFile(filepath.Join(dir, "vitacore-masks", client+".binding"))
		if err == nil && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(string(pin))), []byte(maskDigest(client, token, account, peer))) == 1 {
			return client
		}
	}
	return ""
}

func (a *App) maskRequest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !isLoopbackRemote(r.RemoteAddr) || r.Header.Get("Origin") != "" || a.Pool == nil || a.Persona == nil || a.Memory == nil {
		writeAdminError(w, 403, "仅供本机绑定客户端使用")
		return
	}
	var input maskInput
	if decodeAdminJSON(w, r, &input) != nil {
		writeAdminError(w, 400, "无效请求")
		return
	}
	client := maskClient(r.Header.Get("Authorization"), input.Account, input.Peer)
	if client == "" {
		writeAdminError(w, 403, "绑定无效")
		return
	}
	ctx := r.Context()
	cfg, err := a.readMasks(ctx)
	if err != nil {
		writeAdminError(w, 503, "假面不可用")
		return
	}
	var mask maskProfile
	for _, profile := range cfg.Masks {
		if profile.ID == cfg.Bindings[client] {
			mask = profile
		}
	}
	if !mask.Enabled {
		writeAdminError(w, 403, "假面未启用")
		return
	}
	owner := maskDigest(a.Cfg.TenantID, "qq", input.Peer)
	space := "mask:" + maskDigest(owner, mask.ID)
	mode := a.Persona.ActiveDefaultMode()
	private := !a.Cfg.ForceWorkMode && !strings.EqualFold(r.Header.Get("X-Pavo-Force-Work-Mode"), "true") && a.Cfg.DefaultMode != "incognito" && mode == core.ModeCasualChat && a.Persona.ModeIsolation(mode) == "full"
	capture := private && mask.Capture
	if r.URL.Path == "/internal/masks/ingest" {
		if !capture || input.MaskID != mask.ID || input.Revision != cfg.Revision {
			writeAdminError(w, 409, "采集未启用或绑定已变更")
			return
		}
		a.ingestMask(w, r, input, client, mask.ID, owner, space)
		return
	}
	persona, err := a.Persona.GetPersonaContext(ctx, core.ModeCasualChat)
	if err != nil {
		writeAdminError(w, 503, "核心人格不可用")
		return
	}
	prompt := persona.CompactModelText + "\n## 本次 QQ 私聊假面\n你始终是薇塔（小薇）。所有假面共用同一份人生，亲历的往事可以用第一人称回忆，保留当时的身份与场景，转述和推测不能当作亲历。对外身份和自称使用「" + mask.Name + "」，不主动介绍其他身份。假面只改变表达，不修改核心、权限或事实。\n" + mask.Style
	var recall string
	if private && strings.TrimSpace(input.Query) != "" {
		limited, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		packet, err := a.Memory.Recall(limited, core.RecallRequest{
			TenantID: a.Cfg.TenantID, QueryText: input.Query, AllowedScopes: []string{"personal_life"}, ActiveMode: core.ModeCasualChat,
			BudgetTokens: 900, Automatic: true, AccessTrack: "mcp", RequestID: uuid.NewString(),
		})
		if err == nil && !packet.Degraded {
			a.appendMaskLessons(limited, owner, &packet)
			recall = internalapi.RenderEphemeral(packet)
		}
	}
	writeAdminJSON(w, 200, map[string]any{"mask_id": mask.ID, "name": mask.Name, "revision": cfg.Revision, "capture": capture, "persona": prompt, "memory": recall})
}

var noCapture = regexp.MustCompile("(?i)#private|#不记录|不要记录|不要记住|别记录|别记住|不要写入记忆|只告诉你|只跟你说|别告诉其他|不要共享|不要分享|无痕模式|do not (record|remember|save)|don't (record|remember|save)")

func (a *App) ingestMask(w http.ResponseWriter, r *http.Request, in maskInput, client, mask, owner, space string) {
	if strings.TrimSpace(in.EventID) == "" || len(in.EventID) > 256 || strings.TrimSpace(in.User) == "" || strings.TrimSpace(in.Answer) == "" {
		writeAdminError(w, 400, "需要消息编号与完整对话")
		return
	}
	if noCapture.MatchString(in.User) {
		writeAdminJSON(w, 200, map[string]int{"turns_ingested": 0})
		return
	}
	_, err := a.Pool.Exec(r.Context(), `INSERT INTO mask_spaces(tenant_id,mask_id,owner_hash,space)
       VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, a.Cfg.TenantID, mask, owner, space)
	if err != nil {
		writeAdminError(w, 503, "假面空间未就绪")
		return
	}
	session := "qq:" + mask + ":" + client + ":" + space + ":" + maskDigest(client, in.Account, in.Peer, in.EventID)
	turn := core.TurnIngestRecord{TenantID: a.Cfg.TenantID, SessionID: session, Channel: "qq_" + client, ScopeDomain: "personal_life", TrustTier: core.TrustAssistantDerived, Role: "user", RawContent: in.User}
	answer := turn
	answer.Role = "assistant"
	answer.RawContent = in.Answer
	count, err := a.Memory.IngestTurnsAtomic(r.Context(), []core.TurnIngestRecord{turn, answer}, "extract_turns")
	if err != nil {
		writeAdminError(w, 503, "未能提交对话")
		return
	}
	writeAdminJSON(w, 200, map[string]any{"turns_ingested": count, "queued_async": count > 0})
}
