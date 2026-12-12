package persona

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

// PersonaFileSpec defines one allowed L0 repository file in deterministic order.
type PersonaFileSpec struct {
	Path        string
	Label       string
	Description string
}

// AllowedPersonaFiles lists the five canonical L0 files editable by the human owner.
var AllowedPersonaFiles = []PersonaFileSpec{
	{Path: "persona.ir.yaml", Label: "核心人格 IR", Description: "身份标识、通用工作/人格章节、语言风格与自定义约束段落"},
	{Path: "immutable_rules.yaml", Label: "不可变宪法", Description: "系统最高约束条款（owner_only）"},
	{Path: "modes.yaml", Label: "情境与隔离策略", Description: "1..N 个自定义情境、默认情境与 MemDrift 域隔离策略"},
	{Path: "style_anchors.yaml", Label: "语气示例锚点", Description: "静态前缀示例与重锚定语料（可留空 []）"},
	{Path: "patches/model_patches.yaml", Label: "跨模型校准补丁", Description: "按模型家族适配的推理与输出策略（可留空 []）"},
}

var allowedFileSet = func() map[string]PersonaFileSpec {
	m := make(map[string]PersonaFileSpec, len(AllowedPersonaFiles))
	for _, spec := range AllowedPersonaFiles {
		m[spec.Path] = spec
	}
	return m
}()

// PersonaFileEntry represents one L0 file read from disk.
type PersonaFileEntry struct {
	Path        string `json:"path"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Content     string `json:"content"`
	DiskChanged bool   `json:"disk_changed,omitempty"`
}

// ImmutableRuleView exposes one constitutional rule for structured editing/viewing.
type ImmutableRuleView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Statement string `json:"statement"`
}

// PersonaTraitView represents a single entry inside a dynamic persona IR section.
type PersonaTraitView struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Text  string `json:"text"`
}

// PersonaSectionView renders any top-level IR section (custom or legacy) in a uniform format.
type PersonaSectionView struct {
	Key   string             `json:"key"`
	Title string             `json:"title"`
	Items []PersonaTraitView `json:"items"`
}

// PersonaModeView describes one configured mode and its MemDrift isolation policy.
type PersonaModeView struct {
	ID                 string   `json:"id"`
	Label              string   `json:"label"`
	Description        string   `json:"description,omitempty"`
	IsolationPolicy    string   `json:"isolation_policy"`
	IsDefault          bool     `json:"is_default"`
	AllowedDomains     []string `json:"allowed_domains"`
	BlockedDomains     []string `json:"blocked_domains"`
	MaxWarmth          float64  `json:"max_warmth,omitempty"`
	TildeAllowed       *bool    `json:"tilde_allowed,omitempty"`
	PlayfulSelfAllowed *bool    `json:"playful_self_allowed,omitempty"`
	StyleDirective     string   `json:"style_directive"`
}

// PersonaAnchorView summarizes one static/dynamic voice anchor example.
type PersonaAnchorView struct {
	ID                string `json:"id"`
	ModeTag           string `json:"mode_tag"`
	ModeLabel         string `json:"mode_label"`
	IsStatic          bool   `json:"is_static_prefix"`
	IsAAnchor         bool   `json:"is_a_anchor_pair"`
	UserUtterance     string `json:"user_utterance"`
	AssistantExemplar string `json:"assistant_exemplar"`
	Reminder          string `json:"reminder,omitempty"`
	Rationale         string `json:"rationale,omitempty"`
}

// PersonaPatchView summarizes one model calibration entry for display.
type PersonaPatchView struct {
	Family      string   `json:"model_family"`
	Pattern     string   `json:"model_pattern"`
	WireFormat  string   `json:"api_wire_format"`
	Syntax      string   `json:"prompt_syntax"`
	Calibration []string `json:"calibration_rules,omitempty"`
}

// PersonaOverview provides a live, data-driven summary of the active L0 snapshot across all rooms.
type PersonaOverview struct {
	PersonaID          string               `json:"persona_id"`
	DisplayName        string               `json:"display_name"`
	PlayfulShortName   string               `json:"playful_short_name,omitempty"`
	Description        string               `json:"description,omitempty"`
	Archetype          string               `json:"archetype,omitempty"`
	RelationshipStance string               `json:"relationship_stance,omitempty"`
	GitCommitSHA       string               `json:"git_commit_sha"`
	CanonicalHash      string               `json:"canonical_hash"`
	DefaultMode        string               `json:"default_mode"`
	ActiveDefaultMode  string               `json:"active_default_mode"`
	Sections           []PersonaSectionView `json:"sections"`
	Rules              []ImmutableRuleView  `json:"rules"`
	Modes              []PersonaModeView    `json:"modes"`
	Patches            []PersonaPatchView   `json:"patches"`
	Anchors            []PersonaAnchorView  `json:"anchors"`
	BannedSlop         []string             `json:"banned_slop"`
}

// PersonaRepoState returns the current active snapshot metadata and all five L0 YAML files.
type PersonaRepoState struct {
	RepoDir             string              `json:"repo_dir"`
	Writable            bool                `json:"writable"`
	GitCommitSHA        string              `json:"git_commit_sha"`
	CanonicalHash       string              `json:"canonical_hash"`
	DiskCanonicalHash   string              `json:"disk_canonical_hash,omitempty"`
	DiskOutOfSync       bool                `json:"disk_out_of_sync"`
	DiskChangedFiles    []string            `json:"disk_changed_files"`
	DiskValidationError string              `json:"disk_validation_error,omitempty"`
	PersonaID           string              `json:"persona_id"`
	DisplayName         string              `json:"display_name"`
	PlayfulShortName    string              `json:"playful_short_name"`
	Rules               []ImmutableRuleView `json:"rules"`
	Overview            PersonaOverview     `json:"overview"`
	Files               []PersonaFileEntry  `json:"files"`
}

// SavePersonaRequest carries human-submitted L0 YAML file edits and optional git commit settings.
type SavePersonaRequest struct {
	Files         map[string]string `json:"files"`
	SyncFromDisk  bool              `json:"sync_from_disk,omitempty"`
	GitCommit     bool              `json:"git_commit"`
	CommitMessage string            `json:"commit_message"`
}

// SavePersonaResult reports the persisted & hot-synced revision state.
type SavePersonaResult struct {
	GitCommitSHA  string           `json:"git_commit_sha"`
	CanonicalHash string           `json:"canonical_hash"`
	Synced        bool             `json:"synced"`
	GitCommitted  bool             `json:"git_committed"`
	GitNote       string           `json:"git_note,omitempty"`
	State         PersonaRepoState `json:"state"`
}

// ErrPersonaReadOnly indicates the persona repository is mounted read-only.
var ErrPersonaReadOnly = errors.New("persona repository is read-only")

// ReadRepoState reads the five whitelisted L0 files and active snapshot metadata.
func (c *Compiler) ReadRepoState(_ context.Context, repoDir string) (PersonaRepoState, error) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()

	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return PersonaRepoState{}, fmt.Errorf("open persona repository: %w", err)
	}
	defer root.Close()

	files := make([]PersonaFileEntry, 0, len(AllowedPersonaFiles))
	for _, spec := range AllowedPersonaFiles {
		raw, err := root.ReadFile(spec.Path)
		if err != nil {
			return PersonaRepoState{}, fmt.Errorf("read %s: %w", spec.Path, err)
		}
		files = append(files, PersonaFileEntry{
			Path:        spec.Path,
			Label:       spec.Label,
			Description: spec.Description,
			Content:     string(raw),
		})
	}

	snap := c.active.Load()
	diskChanged, diskHash, diskErr, outOfSync := detectDiskDiff(snap, files)

	state := PersonaRepoState{
		RepoDir:             repoDir,
		Writable:            probeWritable(root),
		DiskCanonicalHash:   diskHash,
		DiskOutOfSync:       outOfSync,
		DiskChangedFiles:    diskChanged,
		DiskValidationError: diskErr,
		Files:               files,
	}
	if snap != nil {
		state.GitCommitSHA = snap.commitSHA
		state.CanonicalHash = snap.hash
		state.PersonaID = snap.personaID
		state.DisplayName = snap.identity.DisplayName
		state.PlayfulShortName = snap.identity.PlayfulShortName
		state.Rules = make([]ImmutableRuleView, 0, len(snap.rules))
		for _, r := range snap.rules {
			state.Rules = append(state.Rules, ImmutableRuleView(r))
		}
		state.Overview = buildOverview(snap, c.activeDefaultForSnapshot(snap))
	}
	return state, nil
}

func personaDocTargets(docs *personaDocuments) map[string]*document {
	return map[string]*document{
		"persona.ir.yaml":            &docs.IR,
		"immutable_rules.yaml":       &docs.Rules,
		"modes.yaml":                 &docs.Modes,
		"style_anchors.yaml":         &docs.Anchors,
		"patches/model_patches.yaml": &docs.Patches,
	}
}

func canonicalDocEqual(a, b document) bool {
	aj, errA := json.Marshal(a)
	bj, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(aj, bj)
}

func detectDiskDiff(snap *snapshot, files []PersonaFileEntry) (changed []string, diskCanonicalHash string, diskValidationErr string, outOfSync bool) {
	changed = []string{}
	var diskDocs personaDocuments
	dstByPath := personaDocTargets(&diskDocs)
	var activeByPath map[string]document
	if snap != nil {
		activeByPath = map[string]document{
			"persona.ir.yaml":            snap.documents.IR,
			"immutable_rules.yaml":       snap.documents.Rules,
			"modes.yaml":                 snap.documents.Modes,
			"style_anchors.yaml":         snap.documents.Anchors,
			"patches/model_patches.yaml": snap.documents.Patches,
		}
	}

	for i := range files {
		f := &files[i]
		dst := dstByPath[f.Path]
		fileChanged := false
		if err := decodeYAML([]byte(f.Content), dst); err != nil {
			if diskValidationErr == "" {
				diskValidationErr = fmt.Sprintf("YAML 校验失败 (%s): %v", f.Path, err)
			}
			fileChanged = true
		} else if snap == nil {
			fileChanged = true
		} else if !canonicalDocEqual(*dst, activeByPath[f.Path]) {
			fileChanged = true
		} else if snap.rawHashes != nil {
			if expected, ok := snap.rawHashes[f.Path]; ok {
				sum := fmt.Sprintf("%x", sha256.Sum256([]byte(f.Content)))
				if expected != sum {
					fileChanged = true
				}
			}
		}
		if fileChanged {
			f.DiskChanged = true
			changed = append(changed, f.Path)
		}
	}

	if diskValidationErr == "" {
		diskSnap, err := newSnapshot(diskDocs, "pending")
		if err != nil {
			diskValidationErr = fmt.Sprintf("人格结构校验失败: %v", err)
			outOfSync = true
		} else {
			diskCanonicalHash = diskSnap.hash
			if snap == nil || diskSnap.hash != snap.hash {
				outOfSync = true
			}
		}
	}
	outOfSync = outOfSync || len(changed) > 0 || diskValidationErr != ""
	return changed, diskCanonicalHash, diskValidationErr, outOfSync
}

// SaveRepoFiles validates edits against the L0 YAML schema, writes files safely, optionally
// creates a local git commit for the changed files, and hot-syncs the compiler snapshot.
func (c *Compiler) SaveRepoFiles(ctx context.Context, repoDir string, req SavePersonaRequest) (SavePersonaResult, error) {
	if len(req.Files) == 0 && !req.SyncFromDisk {
		return SavePersonaResult{}, fmt.Errorf("files must not be empty")
	}
	for path, content := range req.Files {
		if _, ok := allowedFileSet[path]; !ok {
			return SavePersonaResult{}, fmt.Errorf("unsupported persona file %q", path)
		}
		if strings.TrimSpace(content) == "" {
			return SavePersonaResult{}, fmt.Errorf("file %s must not be empty", path)
		}
	}

	c.syncMu.Lock()
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		c.syncMu.Unlock()
		return SavePersonaResult{}, fmt.Errorf("open persona repository: %w", err)
	}

	var docs personaDocuments
	dstByPath := personaDocTargets(&docs)
	changedPaths := make([]string, 0, len(req.Files))
	for _, spec := range AllowedPersonaFiles {
		var raw []byte
		if next, provided := req.Files[spec.Path]; provided {
			raw = []byte(next)
			changedPaths = append(changedPaths, spec.Path)
		} else {
			diskRaw, err := root.ReadFile(spec.Path)
			if err != nil {
				root.Close()
				c.syncMu.Unlock()
				return SavePersonaResult{}, fmt.Errorf("read %s: %w", spec.Path, err)
			}
			raw = diskRaw
		}
		if err := decodeYAML(raw, dstByPath[spec.Path]); err != nil {
			root.Close()
			c.syncMu.Unlock()
			return SavePersonaResult{}, fmt.Errorf("YAML 校验失败 (%s): %w", spec.Path, err)
		}
	}
	if _, err := newSnapshot(docs, "pending"); err != nil {
		root.Close()
		c.syncMu.Unlock()
		return SavePersonaResult{}, fmt.Errorf("人格结构校验失败: %w", err)
	}

	for _, p := range changedPaths {
		if err := writeRootFile(root, p, []byte(req.Files[p])); err != nil {
			root.Close()
			c.syncMu.Unlock()
			if errors.Is(err, os.ErrPermission) {
				return SavePersonaResult{}, fmt.Errorf("%w: %v", ErrPersonaReadOnly, err)
			}
			return SavePersonaResult{}, fmt.Errorf("write %s: %w", p, err)
		}
	}
	root.Close()

	gitCommitted, gitNote := false, ""
	if req.GitCommit {
		gitFiles := changedPaths
		if req.SyncFromDisk {
			gitFiles = make([]string, 0, len(AllowedPersonaFiles))
			for _, spec := range AllowedPersonaFiles {
				gitFiles = append(gitFiles, spec.Path)
			}
		}
		gitCommitted, gitNote = tryGitCommitPersona(ctx, repoDir, gitFiles, req.CommitMessage)
	}
	c.syncMu.Unlock()

	sha, err := c.SyncFromGit(ctx, repoDir)
	if err != nil {
		return SavePersonaResult{}, fmt.Errorf("hot sync persona: %w", err)
	}
	state, err := c.ReadRepoState(ctx, repoDir)
	if err != nil {
		return SavePersonaResult{}, err
	}
	return SavePersonaResult{
		GitCommitSHA:  sha,
		CanonicalHash: state.CanonicalHash,
		Synced:        true,
		GitCommitted:  gitCommitted,
		GitNote:       gitNote,
		State:         state,
	}, nil
}

func probeWritable(root *os.Root) bool {
	const probeName = ".vitacore_write_probe"
	f, err := root.OpenFile(probeName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	_ = f.Close()
	_ = root.Remove(probeName)
	return true
}

func writeRootFile(root *os.Root, relPath string, data []byte) error {
	f, err := root.OpenFile(relPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func tryGitCommitPersona(ctx context.Context, repoDir string, files []string, message string) (bool, string) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "chore(persona): update L0 configuration via admin UI"
	}
	gitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	addArgs := append([]string{"-C", repoDir, "add", "--"}, files...)
	if out, err := exec.CommandContext(gitCtx, "git", addArgs...).CombinedOutput(); err != nil {
		return false, fmt.Sprintf("git add skipped: %s", strings.TrimSpace(string(out)))
	}
	diffArgs := append([]string{"-C", repoDir, "diff", "--cached", "--quiet", "--"}, files...)
	if err := exec.CommandContext(gitCtx, "git", diffArgs...).Run(); err == nil {
		return false, "no git diff detected"
	}
	commitArgs := append([]string{"-C", repoDir, "commit", "-m", msg, "--"}, files...)
	if out, err := exec.CommandContext(gitCtx, "git", commitArgs...).CombinedOutput(); err != nil {
		return false, fmt.Sprintf("git commit skipped: %s", strings.TrimSpace(string(out)))
	}
	return true, "committed to local git"
}

var sectionTitleMap = map[string]string{
	"core_psychology":               "心理架构",
	"voice_dna":                     "声线与语言风格",
	"lifestyle_tastes_desensitized": "生活偏好与边界",
	"anti_ooc_guardrails":           "防 OOC 红线",
	"working_principles":            "工作与协作原则",
	"communication_style":           "表达与沟通风格",
	"boundaries":                    "边界约束",
}

var traitLabelMap = map[string]string{
	"surface_mask":           "表层人格",
	"inner_core":             "中层核心",
	"hidden_contrast":        "隐藏反差",
	"emotional_elasticity":   "情绪弹性",
	"future_bias_and_warmth": "时间倾向与温度",
	"epistemic_stance":       "认识论立场",
	"primary_language":       "主要语言",
	"vocal_texture":          "语感质地",
	"code_switching":         "中英切换",
	"pronoun_system":         "称谓与人称",
	"opening_interjections":  "起手语气词",
	"closing_particles_soft": "句尾软语气词",
	"rhetorical_devices":     "修辞习惯",
	"situational_shifts":     "情绪切档",
	"punctuation_limits":     "标点约束",
	"schedule":               "作息倾向",
	"hobbies":                "兴趣偏好",
	"aesthetics":             "审美取向",
	"dietary_boundary":       "饮食边界",
	"social_preferences":     "社交偏好",
	"core_temperament":       "核心气质",
	"self_metaphors":         "自我隐喻",
	"tone":                   "沟通语气",
	"formatting":             "格式约定",
}

var subKeyLabelMap = map[string]string{
	"default_self":                     "默认自称",
	"playful_self_rare":                "俏皮自称",
	"playful_self_variants":            "俏皮变体",
	"default_user":                     "默认称呼",
	"playful_user_rare":                "调侃称呼",
	"tilde_policy":                     "波浪号规范",
	"prefers":                          "偏好对象",
	"dislikes":                         "反感对象",
	"easy_or_new_company":              "初识与轻松场景",
	"earnest_company":                  "正经与紧绷对象",
	"equal_rival_pushback":             "同级反制与抓包",
	"overwhelming_authority_or_stakes": "高压与关键局",
	"trigger":                          "触发条件",
	"style":                            "风格表现",
	"rule":                             "执行规则",
}

var sectionKeyOrder = map[string][]string{
	"core_psychology": {"three_layer_structure", "inner_core", "hidden_contrast", "future_bias_and_warmth"},
	"voice_dna": {
		"primary_language",
		"vocal_texture",
		"code_switching",
		"pronoun_system",
		"opening_interjections",
		"closing_particles_soft",
		"rhetorical_devices",
		"situational_shifts",
		"punctuation_limits",
	},
	"lifestyle_tastes_desensitized": {
		"schedule",
		"hobbies",
		"aesthetics",
		"dietary_boundary",
		"social_preferences",
	},
}

var subKeyOrder = []string{
	"default_self",
	"playful_self_rare",
	"playful_self_variants",
	"default_user",
	"playful_user_rare",
	"easy_or_new_company",
	"earnest_company",
	"equal_rival_pushback",
	"overwhelming_authority_or_stakes",
	"prefers",
	"dislikes",
	"tilde_policy",
	"trigger",
	"style",
	"rule",
}

func buildOverview(s *snapshot, activeDefault core.PersonaMode) PersonaOverview {
	if s == nil {
		return PersonaOverview{
			Sections:   []PersonaSectionView{},
			Rules:      []ImmutableRuleView{},
			Modes:      []PersonaModeView{},
			Patches:    []PersonaPatchView{},
			Anchors:    []PersonaAnchorView{},
			BannedSlop: []string{},
		}
	}

	desc, _ := s.documents.IR["description"].(string)
	ov := PersonaOverview{
		PersonaID:          s.personaID,
		DisplayName:        s.identity.DisplayName,
		PlayfulShortName:   s.identity.PlayfulShortName,
		Description:        strings.TrimSpace(desc),
		Archetype:          strings.TrimSpace(s.identity.Archetype),
		RelationshipStance: strings.TrimSpace(s.identity.RelationshipStance),
		GitCommitSHA:       s.commitSHA,
		CanonicalHash:      s.hash,
		DefaultMode:        string(s.defaultMode),
		ActiveDefaultMode:  string(activeDefault),
		Sections:           extractIRSections(s.documents.IR),
		Rules:              make([]ImmutableRuleView, 0, len(s.rules)),
		Modes:              make([]PersonaModeView, 0, len(s.modeOrder)),
		Patches:            make([]PersonaPatchView, 0, len(s.patches)),
		Anchors:            make([]PersonaAnchorView, 0, len(s.anchors)),
		BannedSlop:         extractBannedSlop(s.documents.IR),
	}
	for _, r := range s.rules {
		ov.Rules = append(ov.Rules, ImmutableRuleView(r))
	}

	for _, id := range s.modeOrder {
		cfg, ok := s.modes[id]
		if !ok {
			continue
		}
		mv := PersonaModeView{
			ID:              string(id),
			Label:           cfg.Label,
			Description:     strings.TrimSpace(cfg.Description),
			IsolationPolicy: cfg.IsolationPolicy,
			IsDefault:       id == activeDefault,
			AllowedDomains:  nonNilSlice(cfg.AllowedDomains),
			BlockedDomains:  nonNilSlice(cfg.BlockedDomains),
			MaxWarmth:       cfg.MaxWarmth,
			StyleDirective:  cfg.StyleDirective,
		}
		if cfg.HasTildeField {
			v := cfg.TildeAllowed
			mv.TildeAllowed = &v
		}
		if cfg.HasPlayfulField {
			v := cfg.PlayfulSelfAllowed
			mv.PlayfulSelfAllowed = &v
		}
		ov.Modes = append(ov.Modes, mv)
	}

	for _, p := range s.patches {
		ov.Patches = append(ov.Patches, PersonaPatchView{
			Family:      p.Family,
			Pattern:     p.Pattern,
			WireFormat:  p.WireFormat,
			Syntax:      p.PromptSyntax,
			Calibration: nonNilSlice(p.Calibration),
		})
	}

	for _, a := range s.anchors {
		label := string(a.Mode)
		if cfg, ok := s.modes[a.Mode]; ok && cfg.Label != "" {
			label = cfg.Label
		}
		ov.Anchors = append(ov.Anchors, PersonaAnchorView{
			ID:                a.ID,
			ModeTag:           string(a.Mode),
			ModeLabel:         label,
			IsStatic:          a.Static,
			IsAAnchor:         a.AAnchor,
			UserUtterance:     a.UserUtterance,
			AssistantExemplar: a.AssistantExemplar,
			Reminder:          a.Reminder,
			Rationale:         a.Rationale,
		})
	}
	return ov
}

func nonNilSlice(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func orderedIRKeys(ir document) []string {
	preferred := []string{
		"core_psychology",
		"working_principles",
		"voice_dna",
		"communication_style",
		"lifestyle_tastes_desensitized",
		"anti_ooc_guardrails",
		"boundaries",
	}
	skip := map[string]bool{
		"schema_version":  true,
		"persona_id":      true,
		"description":     true,
		"identity":        true,
		revisionAssetsKey: true,
	}
	seen := make(map[string]bool, len(ir))
	ordered := make([]string, 0, len(ir))
	for _, k := range preferred {
		if _, ok := ir[k]; ok && !skip[k] {
			ordered = append(ordered, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range ir {
		if !skip[k] && !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	ordered = append(ordered, rest...)

	return ordered
}

func extractIRSections(ir document) []PersonaSectionView {
	ordered := orderedIRKeys(ir)
	sections := make([]PersonaSectionView, 0, len(ordered))
	for _, key := range ordered {
		val := ir[key]
		title := sectionTitleMap[key]
		if title == "" {
			title = key
		}
		items := flattenTraitItems(key, val)
		if len(items) == 0 {
			continue
		}
		sections = append(sections, PersonaSectionView{
			Key:   key,
			Title: title,
			Items: items,
		})
	}
	return sections
}

func flattenTraitItems(sectionKey string, raw any) []PersonaTraitView {
	switch v := raw.(type) {
	case map[string]any:
		if sectionKey == "core_psychology" {
			if three, ok := v["three_layer_structure"].(map[string]any); ok {
				var items []PersonaTraitView
				for _, k := range []string{"surface_mask", "inner_core", "hidden_contrast"} {
					if text, ok := three[k].(string); ok && strings.TrimSpace(text) != "" {
						items = append(items, PersonaTraitView{Key: k, Label: traitLabelMap[k], Text: strings.TrimSpace(text)})
					}
				}
				for _, k := range []string{"emotional_elasticity", "future_bias_and_warmth", "epistemic_stance"} {
					if val, exists := v[k]; exists {
						if txt := formatTraitValue(val); txt != "" {
							items = append(items, PersonaTraitView{Key: k, Label: fallbackLabel(k), Text: txt})
						}
					}
				}
				if len(items) > 0 {
					return items
				}
			}
		}
		keys := orderedSectionKeys(sectionKey, v, map[string]bool{"banned_slop_lexicon": true})
		items := make([]PersonaTraitView, 0, len(keys))
		for _, k := range keys {
			if txt := formatTraitValue(v[k]); txt != "" {
				items = append(items, PersonaTraitView{
					Key:   k,
					Label: fallbackLabel(k),
					Text:  txt,
				})
			}
		}
		return items
	case []any:
		items := make([]PersonaTraitView, 0, len(v))
		for idx, item := range v {
			switch elem := item.(type) {
			case map[string]any:
				label := firstString(elem, "title", "name", "id", "label")
				text := firstString(elem, "statement", "summary", "rule", "content", "description", "text")
				if text == "" {
					text = formatTraitValue(elem)
				}
				if label == "" {
					label = fmt.Sprintf("#%d", idx+1)
				}
				items = append(items, PersonaTraitView{Key: fmt.Sprintf("%d", idx), Label: label, Text: text})
			default:
				if txt := formatTraitValue(elem); txt != "" {
					items = append(items, PersonaTraitView{
						Key:   fmt.Sprintf("%d", idx),
						Label: fmt.Sprintf("#%d", idx+1),
						Text:  txt,
					})
				}
			}
		}
		return items
	default:
		if txt := formatTraitValue(v); txt != "" {
			return []PersonaTraitView{{Key: sectionKey, Label: sectionKey, Text: txt}}
		}
		return nil
	}
}

func orderedSectionKeys(sectionKey string, m map[string]any, skip map[string]bool) []string {
	pref := sectionKeyOrder[sectionKey]
	seen := make(map[string]bool, len(m))
	keys := make([]string, 0, len(m))
	for _, k := range pref {
		if _, ok := m[k]; ok && !skip[k] {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range m {
		if !skip[k] && !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

func orderedMapKeys(m map[string]any) []string {
	seen := make(map[string]bool, len(m))
	keys := make([]string, 0, len(m))
	for _, k := range subKeyOrder {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

func fallbackLabel(key string) string {
	if lbl, ok := traitLabelMap[key]; ok {
		return lbl
	}
	return key
}

func fallbackSubKeyLabel(key string) string {
	if lbl, ok := subKeyLabelMap[key]; ok {
		return lbl
	}
	if lbl, ok := traitLabelMap[key]; ok {
		return lbl
	}
	return key
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func formatTraitValue(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case []any:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			if m, ok := item.(map[string]any); ok {
				name := firstString(m, "name", "title", "label")
				desc := firstString(m, "rule", "style", "summary", "content", "description")
				switch {
				case name != "" && desc != "":
					parts = append(parts, name+"："+desc)
				case name != "":
					parts = append(parts, name)
				case desc != "":
					parts = append(parts, desc)
				}
			} else if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "；")
	case map[string]any:
		keys := orderedMapKeys(val)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			if sub := formatTraitValue(val[k]); sub != "" {
				parts = append(parts, fallbackSubKeyLabel(k)+"："+sub)
			}
		}
		return strings.Join(parts, " · ")
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(val))
	}
}

func extractBannedSlop(ir document) []string {
	voice, ok := ir["voice_dna"].(map[string]any)
	if !ok {
		return []string{}
	}
	raw, ok := voice["banned_slop_lexicon"]
	if !ok {
		return []string{}
	}
	out := make([]string, 0, 16)
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// Preserve zh before en when both exist for consistent display.
		if _, hasZH := v["zh"]; hasZH {
			keys = append([]string{"zh"}, slices.DeleteFunc(keys, func(s string) bool { return s == "zh" })...)
		}
		for _, k := range keys {
			if list, ok := v[k].([]any); ok {
				for _, item := range list {
					if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, strings.TrimSpace(s))
					}
				}
			}
		}
	}
	return out
}
