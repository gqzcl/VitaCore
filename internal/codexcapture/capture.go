// Package codexcapture pairs opt-in Codex native events. It never reads transcripts.
package codexcapture

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/memory"
)

// Match only the date/chat layout of projectless desktop chats. Do not
// accidentally authorize a project nested under a chat or a symlink outside.
func Matches(root, cwd string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(cwd) {
		return false
	}
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	w, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false
	}
	if filepath.Dir(filepath.Dir(w)) != r {
		return false
	}
	_, err = time.Parse("2006-01-02", filepath.Base(filepath.Dir(w)))
	return err == nil
}

type Event struct {
	Name    string `json:"hook_event_name"`
	CWD     string `json:"cwd"`
	Session string `json:"session_id"`
	Turn    string `json:"turn_id"`
	Prompt  string `json:"prompt"`
	Answer  string `json:"last_assistant_message"`
	Mode    string `json:"permission_mode"`
	Active  bool   `json:"stop_hook_active"`
	Agent   string `json:"agent_id"`
}

// A cue requests review only. It cannot authorize a write or identify a target.
var correctionCue = regexp.MustCompile("(?i)你.{0,5}记错|你.{0,5}理解错|我纠正|纠正你|更正一下|纠正一下|只是那一次|只[限是](?:这|那)一?次|别当成.{0,6}(?:偏好|习惯)|不再喜欢|我现在不住|you (?:misremembered|got that wrong)|only (?:that|this) time")

type Pair struct {
	CheckIDs string `json:"check_ids,omitempty"`
	Retried  bool   `json:"retried,omitempty"`
	Session  string `json:"session_id"`
	CWD      string `json:"cwd"`
	Prompt   string `json:"user_text"`
	Answer   string `json:"assistant_text,omitempty"`
}

type Store struct {
	Project    bool
	CaptureAll bool
	Recall     func(context.Context, string, bool) (string, []string)
	Root, Dir  string
	// Allow rechecks the server's current privacy policy before staging or delivering.
	Allow func() (bool, error)
	Send  func(context.Context, Pair) (int, error)
}
type Output struct {
	Decision string   `json:"decision,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Message  string   `json:"systemMessage,omitempty"`
	Details  *Details `json:"hookSpecificOutput,omitempty"`
}

type Details struct {
	Event   string `json:"hookEventName"`
	Context string `json:"additionalContext"`
}

func signal(text string) Output {
	return Output{Details: &Details{"UserPromptSubmit", "VitaCore · " + text}}
}

func save(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func read(path string) (Pair, bool) {
	var p Pair
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &p) != nil {
		return Pair{}, false
	}
	return p, p.Session != "" && p.Prompt != ""
}

func clean(text string) string {
	text, _ = (memory.Defense{}).CleanText(text)
	return strings.TrimSpace(text)
}

func isPrivate(text string) bool {
	text = strings.ToLower(text)
	for _, phrase := range []string{"不要记录", "不要记住", "不要写入记忆", "别记住", "别记录", "这段不要记", "不要保存", "别保存", "不入库", "无痕模式", "/incognito", "don't remember", "do not remember", "do not save this", "don't save this", "do not record", "don't record", "qq-cat-sandbox"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 100 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isUnder(path, base string) bool {
	return path == base || strings.HasPrefix(path, base+"/")
}

func isDeniedPathWithHome(resolved, homeDir string) bool {
	p := filepath.Clean(resolved)
	if p == "/" || p == "." {
		return true
	}
	for _, root := range []string{
		"/tmp", "/private/tmp", "/var", "/private/var",
		"/etc", "/private/etc", "/System", "/Library",
		"/Applications", "/usr", "/bin", "/sbin", "/dev", "/cores", "/opt",
	} {
		if isUnder(p, root) {
			return true
		}
	}
	if homeDir != "" && filepath.IsAbs(homeDir) {
		hRaw := filepath.Clean(homeDir)
		hRes := hRaw
		if rh, err := filepath.EvalSymlinks(hRaw); err == nil {
			hRes = filepath.Clean(rh)
		}
		for _, rel := range []string{
			".ssh", ".gnupg", ".aws", ".kube", ".docker",
			".password-store", ".config/pavo", ".config/vitacore-mobile",
			"Library", ".Trash",
		} {
			if isUnder(p, filepath.Join(hRaw, rel)) || isUnder(p, filepath.Join(hRes, rel)) {
				return true
			}
		}
	}
	for _, part := range strings.Split(p, string(filepath.Separator)) {
		if part == ".git" || part == "qq-cat-sandbox" {
			return true
		}
	}
	return false
}

func isDeniedPath(resolved string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return isDeniedPathWithHome(resolved, home)
}

func isNoise(text string) bool {
	return strings.HasPrefix(text, "# Overview") &&
		strings.Contains(text, "Generate 0 to 3 hyperpersonalized suggestions for what this user can do with Codex")
}

func (s Store) Accepts(cwd string) bool {
	if !s.Project {
		return Matches(s.Root, cwd)
	}
	if s.CaptureAll {
		if !filepath.IsAbs(cwd) {
			return false
		}
		dir, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			return false
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return false
		}
		return !isDeniedPath(dir)
	}
	if !filepath.IsAbs(s.Root) || !filepath.IsAbs(cwd) {
		return false
	}
	root, err := filepath.EvalSymlinks(s.Root)
	if err != nil || root == "/" {
		return false
	}
	dir, err := filepath.EvalSymlinks(cwd)
	return err == nil && filepath.Dir(dir) == root
}

var (
	recallCue = regexp.MustCompile(`(?i)记得|记忆里|回忆|回顾|当时|上次|进展|做到哪|接着做|继续上|进度|之前|以前|原来怎么|后来|昨天|前天|上周|上个|最近几|曾经|那次|那天|那时候|我们一起|还记|我的偏好|我的习惯|按惯例|往常|老规矩|接着上|沿用|照旧|按之前|怎么解决的|踩过|又遇到|又失败|经验|复盘|档案|知识库|时间线|上回|之前说过|\b(?:remember|last time|previously|yesterday|timeline|last week|used to|as usual|past decision)\b`)
	noLookup  = regexp.MustCompile(`(?i)不要.{0,8}(?:查|读取|回忆|检索)|别查|不用查|不要用记忆|别用记忆|不许查|禁止.{0,6}(?:查|回忆)|只凭|仅凭|不要使用记忆|do not (?:search|recall|use)|don't (?:search|recall|use)`)
)

func WantsRecall(text string, review bool) bool {
	return len(text) <= 4096 && !noLookup.MatchString(text) && (review || recallCue.MatchString(text))
}

func (s Store) Handle(ctx context.Context, e Event) Output {
	if !s.Accepts(e.CWD) || !validID(e.Session) || !validID(e.Turn) || e.Agent != "" {
		return Output{}
	}
	id := "codex:" + e.Session + ":" + e.Turn
	base := filepath.Join(s.Dir, fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
	pending, queue := base+".pending", base+".queue"
	if e.Name == "Interrupt" || e.Mode == "plan" {
		os.Remove(pending)
		if e.Name == "UserPromptSubmit" {
			return signal("计划模式，本轮不自动记录。")
		}
		return Output{}
	}
	switch e.Name {
	case "UserPromptSubmit":
		os.Remove(pending)
		text := clean(e.Prompt)
		if isNoise(text) {
			return Output{}
		}
		if text == "" || strings.HasPrefix(text, "#不记录") || strings.HasPrefix(text, "#private") || isPrivate(text) {
			return signal("本轮不记录。禁止提交这轮对话或提炼记忆。")
		}
		ok, err := s.Allow()
		if err != nil {
			return signal("本轮采集暂不可用，稍后重试。")
		}
		if !ok {
			return signal("本轮采集已隔离，不记录。")
		}
		p := Pair{Session: id, CWD: e.CWD, Prompt: text}
		var extra string
		review := len(text) <= 4096 && correctionCue.MatchString(text)
		if s.Recall != nil && !noLookup.MatchString(text) {
			var ids []string
			extra, ids = s.Recall(ctx, text, review)
			if review && len(ids) > 0 {
				p.CheckIDs = strings.Join(ids, ",")
			}
		}
		if os.MkdirAll(s.Dir, 0700) != nil || save(pending, p) != nil {
			return signal("暂存失败，未安排自动采集。")
		}
		out := signal("本轮 session_id=" + id + "。已暂存本轮请求，Stop 将自动分流，勿重复 commit_memory。")
		if WantsRecall(text, review) {
			switch {
			case review:
				out.Details.Context += " 明确纠正时先 recall_memory 核对目标，再 update_memory 并复查。"
			case extra == "":
				out.Details.Context += " 用 recall_memory 查具体主题和时间，区分已验证的结果与尚未完成的计划。"
			default:
				out.Details.Context += " 按日期核对经过与结果，缺少后续时再按主题补查。"
			}
		}
		out.Details.Context += extra
		return out
	case "Stop":
		p, ok := read(pending)
		if e.Active && !p.Retried {
			os.Remove(pending)
			return Output{}
		}
		if !ok || p.Session != id || p.CWD != e.CWD {
			return Output{}
		}
		// A privacy change cancels a staged prompt. A transient failure can
		// still be retried, since the start of the turn was authorized.
		allowed, policyErr := s.Allow()
		if policyErr == nil && !allowed {
			os.Remove(pending)
			return Output{Message: "VitaCore 当前模式不允许采集，已取消本轮暂存。"}
		}
		answer, _, _ := strings.Cut(e.Answer, "<oai-mem-citation>")
		p.Answer = clean(answer)
		if p.Answer == "" {
			os.Remove(pending)
			return Output{}
		}
		// Only request a second pass if every originally visible fact still
		// appears. Changed ranking or failed recall is never proof of success.
		if allowed && policyErr == nil && !p.Retried && p.CheckIDs != "" && s.Recall != nil {
			_, current := s.Recall(ctx, p.Prompt, true)
			unchanged := true
			for _, id := range strings.Split(p.CheckIDs, ",") {
				if !slices.Contains(current, id) {
					unchanged = false
					break
				}
			}
			if unchanged {
				retry := p
				retry.Answer = ""
				retry.Retried = true
				if save(pending, retry) == nil {
					return Output{Decision: "block", Reason: "VitaCore 复查仍召回原事实。请核对本人是否明确纠正了其中一条。仅在确定且允许时用 update_memory 更新对应 ID 和变化的 object_value，再 recall_memory 核对新旧内容。若无关、已正确、仅讨论或禁止写入，保持原样。未验证勿声称已修正。"}
				}
			}
		}
		p.CheckIDs = ""
		p.Retried = false
		if err := save(queue, p); err != nil {
			return Output{Message: "VitaCore 本轮暂存失败，未提交。"}
		}
		os.Remove(pending)
		if policyErr != nil || !s.deliver(ctx, queue, p, true) {
			return Output{Message: "VitaCore 本轮已在本地排队，尚未确认入库。"}
		}
	}
	return Output{}
}

func (s Store) deliver(ctx context.Context, path string, p Pair, checked bool) bool {
	if p.Answer == "" || !s.Accepts(p.CWD) {
		return false
	}
	if !checked {
		if allowed, err := s.Allow(); err != nil {
			return false
		} else if !allowed {
			// A later mode switch must not resurrect cancelled content.
			return os.Remove(path) == nil
		}
	}
	count, err := s.Send(ctx, p)
	if errors.Is(err, errCancelled) {
		return os.Remove(path) == nil
	}
	if err != nil {
		return false
	}
	// Zero may be a replay or a forgotten session. Never claim extraction.
	receipt := struct {
		Session  string    `json:"session_id"`
		Inserted int       `json:"turns_ingested"`
		At       time.Time `json:"at"`
	}{p.Session, count, time.Now().UTC()}
	receiptPath := strings.TrimSuffix(path, ".queue") + ".receipt"
	if _, err := os.Stat(receiptPath); count == 0 && err == nil {
		return os.Remove(path) == nil
	}
	if save(receiptPath, receipt) != nil {
		return false
	}
	return os.Remove(path) == nil
}

// Retry uses the same session and content on each delivery. Expire orphaned
// prompts, undelivered pairs and metadata so the spool is not a second archive.
func (s Store) Retry(ctx context.Context) (left int, err error) {
	files, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	for _, entry := range files {
		if ctx.Err() != nil {
			return left, ctx.Err()
		}
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		ext := filepath.Ext(name)
		if ext != ".pending" && ext != ".queue" && ext != ".receipt" && !strings.HasPrefix(name, ".tmp-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(s.Dir, name)
		ttl := 24 * time.Hour
		if ext == ".receipt" {
			ttl = 7 * 24 * time.Hour
		}
		if time.Since(info.ModTime()) > ttl {
			os.Remove(path)
			continue
		}
		if ext == ".queue" {
			p, ok := read(path)
			if !ok || !s.deliver(ctx, path, p, false) {
				left++
			}
		}
	}
	return left, nil
}
