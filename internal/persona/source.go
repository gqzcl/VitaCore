package persona

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vitacore/vitacore/internal/core"
	"gopkg.in/yaml.v3"
)

type document = map[string]any

type personaDocuments struct {
	IR      document `json:"ir"`
	Rules   document `json:"immutable_rules"`
	Modes   document `json:"modes"`
	Anchors document `json:"style_anchors"`
	Patches document `json:"model_patches"`
}

type identity struct {
	DisplayName        string `json:"display_name"`
	PlayfulShortName   string `json:"playful_short_name"`
	Archetype          string `json:"archetype"`
	CoreTemperament    string `json:"core_temperament"`
	RelationshipStance string `json:"relationship_stance"`
}

type immutableRule struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Statement string `json:"statement"`
}

const (
	IsolationFull         = "full"
	IsolationWorkIsolated = "work_isolated"
	IsolationIncognito    = "incognito"
)

type modeConfig struct {
	Label              string   `json:"label"`
	Description        string   `json:"description,omitempty"`
	IsolationPolicy    string   `json:"isolation_policy,omitempty"`
	ReasoningProfile   string   `json:"reasoning_profile,omitempty"`
	StyleDirective     string   `json:"style_directive"`
	TildeAllowed       bool     `json:"tilde_allowed"`
	PlayfulSelfAllowed bool     `json:"playful_self_allowed"`
	MaxWarmth          float64  `json:"max_warmth"`
	AllowedDomains     []string `json:"allowed_domains"`
	BlockedDomains     []string `json:"blocked_domains"`
	HasTildeField      bool     `json:"-"`
	HasPlayfulField    bool     `json:"-"`
}

type styleAnchor struct {
	ID                string           `json:"id"`
	Mode              core.PersonaMode `json:"mode_tag"`
	TopicTags         []string         `json:"topic_tags"`
	Static            bool             `json:"is_static_prefix"`
	AAnchor           bool             `json:"is_a_anchor_pair"`
	UserUtterance     string           `json:"user_utterance"`
	AssistantExemplar string           `json:"assistant_exemplar"`
	Reminder          string           `json:"reminder,omitempty"`
	Rationale         string           `json:"rationale"`
	QualityScore      *float32         `json:"quality_score"`
}

type modelPatch struct {
	Family       string   `json:"model_family"`
	Pattern      string   `json:"model_pattern"`
	WireFormat   string   `json:"api_wire_format"`
	PromptSyntax string   `json:"prompt_syntax"`
	Thinking     document `json:"thinking_config"`
	Sampling     document `json:"sampling_guardrail"`
	Calibration  []string `json:"calibration_rules"`
	CacheMin     int32    `json:"cache_min_tokens"`
	Priority     *int32   `json:"priority"`
}

type snapshot struct {
	documents                   personaDocuments
	rawHashes                   map[string]string
	commitSHA                   string
	hash                        string
	personaID                   string
	schema                      string
	identity                    identity
	rules                       []immutableRule
	modes                       map[core.PersonaMode]modeConfig
	defaultMode                 core.PersonaMode
	modeOrder                   []core.PersonaMode
	fullProfile, compactProfile string
	staticLimits                map[string]int
	anchors                     []styleAnchor
	patches                     []modelPatch
}

func loadSnapshot(ctx context.Context, repoDir string) (*snapshot, error) {
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return nil, fmt.Errorf("open persona repository: %w", err)
	}
	defer root.Close()

	if info, err := root.Lstat("patches"); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("persona repository requires a regular patches directory")
	}
	var docs personaDocuments
	files := []struct {
		path string
		dst  *document
	}{
		{"persona.ir.yaml", &docs.IR},
		{"immutable_rules.yaml", &docs.Rules},
		{"modes.yaml", &docs.Modes},
		{"style_anchors.yaml", &docs.Anchors},
		{"patches/model_patches.yaml", &docs.Patches},
	}
	rawHash := sha256.New()
	rawHashes := make(map[string]string, len(files))
	for _, file := range files {
		info, err := root.Lstat(file.path)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", file.path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s must be a regular file", file.path)
		}
		raw, err := root.ReadFile(file.path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", file.path, err)
		}
		if err := decodeYAML(raw, file.dst); err != nil {
			return nil, fmt.Errorf("parse %s: %w", file.path, err)
		}
		rawHashes[file.path] = fmt.Sprintf("%x", sha256.Sum256(raw))
		fmt.Fprintf(rawHash, "%s:%d:", file.path, len(raw))
		rawHash.Write(raw)
	}

	gitCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(gitCtx, "git", "-C", repoDir, "rev-parse", "HEAD").Output()
	commitSHA := strings.TrimSpace(string(out))
	if err != nil || commitSHA == "" {
		commitSHA = fmt.Sprintf("%x", rawHash.Sum(nil)[:20])
	}
	s, err := newSnapshot(docs, commitSHA)
	if err != nil {
		return nil, err
	}
	s.rawHashes = rawHashes
	return s, nil
}

func decodeYAML(raw []byte, dst *document) error {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if len(*dst) == 0 {
		return fmt.Errorf("expected a nonempty mapping")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected a single YAML document")
	}
	return nil
}

func newSnapshot(docs personaDocuments, commitSHA string) (*snapshot, error) {
	canonical, err := json.Marshal(docs)
	if err != nil {
		return nil, fmt.Errorf("encode canonical persona: %w", err)
	}
	var parsed struct {
		IR struct {
			PersonaID string   `json:"persona_id"`
			Schema    string   `json:"schema_version"`
			Identity  identity `json:"identity"`
		} `json:"ir"`
		Rules struct {
			Items []immutableRule `json:"rules"`
		} `json:"immutable_rules"`
		Modes struct {
			DefaultMode core.PersonaMode                `json:"default_mode"`
			Items       map[core.PersonaMode]modeConfig `json:"modes"`
		} `json:"modes"`
		Anchors struct {
			Limits map[string]int `json:"static_limits"`
			Items  []styleAnchor  `json:"anchors"`
		} `json:"style_anchors"`
		Patches struct {
			Items []modelPatch `json:"patches"`
		} `json:"model_patches"`
	}
	if err := json.Unmarshal(canonical, &parsed); err != nil {
		return nil, fmt.Errorf("decode persona snapshot: %w", err)
	}
	if parsed.IR.PersonaID == "" || parsed.IR.Schema == "" || parsed.IR.Identity.DisplayName == "" {
		return nil, fmt.Errorf("persona IR requires persona_id, schema_version and identity.display_name")
	}
	if len(parsed.Rules.Items) == 0 {
		return nil, fmt.Errorf("persona snapshot requires at least one rule in immutable_rules.yaml")
	}
	if len(parsed.Modes.Items) == 0 {
		return nil, fmt.Errorf("persona snapshot requires at least one mode in modes.yaml")
	}
	if parsed.Anchors.Items == nil {
		parsed.Anchors.Items = []styleAnchor{}
	}
	if parsed.Patches.Items == nil {
		parsed.Patches.Items = []modelPatch{}
	}

	var rawModes struct {
		Modes map[string]map[string]any `json:"modes"`
	}
	if modesRaw, err := json.Marshal(docs.Modes); err == nil {
		_ = json.Unmarshal(modesRaw, &rawModes)
	}

	for id, cfg := range parsed.Modes.Items {
		if strings.TrimSpace(string(id)) == "" {
			return nil, fmt.Errorf("persona mode key must not be empty")
		}
		if strings.TrimSpace(cfg.StyleDirective) == "" {
			return nil, fmt.Errorf("missing style_directive for persona mode %q", id)
		}
		if strings.TrimSpace(cfg.Label) == "" {
			cfg.Label = string(id)
		}
		if rawFields, ok := rawModes.Modes[string(id)]; ok {
			_, cfg.HasTildeField = rawFields["tilde_allowed"]
			_, cfg.HasPlayfulField = rawFields["playful_self_allowed"]
		}
		policy, err := normalizeIsolationPolicy(id, cfg)
		if err != nil {
			return nil, err
		}
		cfg.IsolationPolicy = policy
		// Adapt legacy mode files in memory, without rewriting the human-owned source.
		if policy == IsolationWorkIsolated && !slices.Contains(cfg.BlockedDomains, "*") {
			cfg.BlockedDomains = slices.DeleteFunc(cfg.BlockedDomains, func(tag string) bool { return tag == "personal_life" })
			for _, tag := range core.ResolveEffectiveScopes(nil, id, false) {
				if !slices.Contains(cfg.AllowedDomains, tag) && !slices.Contains(cfg.BlockedDomains, tag) {
					cfg.AllowedDomains = append(cfg.AllowedDomains, tag)
				}
			}
		}
		parsed.Modes.Items[id] = cfg
	}

	defaultMode, modeOrder, err := resolveModeOrder(parsed.Modes.DefaultMode, parsed.Modes.Items)
	if err != nil {
		return nil, err
	}

	for family, n := range parsed.Anchors.Limits {
		if n < 0 || n > 4 {
			return nil, fmt.Errorf("static_limits.%s must be between 0 and 4", family)
		}
	}
	anchorIDs := make(map[string]bool, len(parsed.Anchors.Items))
	for _, anchor := range parsed.Anchors.Items {
		if anchor.ID == "" || anchorIDs[anchor.ID] {
			return nil, fmt.Errorf("style anchor ID %q is empty or duplicated", anchor.ID)
		}
		anchorIDs[anchor.ID] = true
	}
	patchIDs := make(map[[2]string]bool, len(parsed.Patches.Items))
	for _, patch := range parsed.Patches.Items {
		id := [2]string{patch.Family, patch.Pattern}
		if patch.Family == "" || patch.Pattern == "" || patchIDs[id] {
			return nil, fmt.Errorf("model patch family and pattern %q are empty or duplicated", id)
		}
		patchIDs[id] = true
	}
	s := &snapshot{
		documents: docs, commitSHA: commitSHA, hash: fmt.Sprintf("%x", sha256.Sum256(canonical)),
		personaID: parsed.IR.PersonaID, schema: parsed.IR.Schema, identity: parsed.IR.Identity,
		rules: parsed.Rules.Items, modes: parsed.Modes.Items,
		defaultMode: defaultMode, modeOrder: modeOrder,
		staticLimits: parsed.Anchors.Limits, anchors: parsed.Anchors.Items, patches: parsed.Patches.Items,
	}
	s.fullProfile = profileText(s, false)
	s.compactProfile = profileText(s, true)
	return s, nil
}

func normalizeIsolationPolicy(mode core.PersonaMode, cfg modeConfig) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(cfg.IsolationPolicy))
	if raw != "" {
		switch raw {
		case IsolationFull, IsolationWorkIsolated, IsolationIncognito:
			return raw, nil
		default:
			return "", fmt.Errorf("invalid isolation_policy %q for persona mode %q (want full, work_isolated, or incognito)", cfg.IsolationPolicy, mode)
		}
	}
	id := strings.ToLower(string(mode))
	if id == string(core.ModeIncognito) || slices.Contains(cfg.BlockedDomains, "*") {
		return IsolationIncognito, nil
	}
	if id == "work" || strings.HasPrefix(id, "work_") ||
		slices.Contains(cfg.BlockedDomains, "personal_life") ||
		slices.Contains(cfg.BlockedDomains, "diary") {
		return IsolationWorkIsolated, nil
	}
	return IsolationFull, nil
}

func resolveModeOrder(explicitDefault core.PersonaMode, modes map[core.PersonaMode]modeConfig) (core.PersonaMode, []core.PersonaMode, error) {
	def := core.PersonaMode(strings.TrimSpace(string(explicitDefault)))
	if def != "" {
		if _, ok := modes[def]; !ok {
			return "", nil, fmt.Errorf("default_mode %q is not defined in modes.yaml", def)
		}
	}

	preferred := []core.PersonaMode{
		core.ModeCasualChat,
		"default",
		core.ModeWorkEngineering,
		core.ModeWorkAnalysis,
		core.ModeIncognito,
	}
	extra := make([]core.PersonaMode, 0, len(modes))
	seen := make(map[core.PersonaMode]bool, len(modes))
	for id := range modes {
		extra = append(extra, id)
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i] < extra[j] })

	if def == "" {
		for _, cand := range preferred {
			if _, ok := modes[cand]; ok {
				def = cand
				break
			}
		}
		if def == "" && len(extra) > 0 {
			def = extra[0]
		}
	}

	order := make([]core.PersonaMode, 0, len(modes))
	add := func(m core.PersonaMode) {
		if m == "" || seen[m] {
			return
		}
		if _, ok := modes[m]; ok {
			seen[m] = true
			order = append(order, m)
		}
	}
	add(def)
	for _, cand := range []core.PersonaMode{core.ModeCasualChat, "default", core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeIncognito} {
		add(cand)
	}
	for _, id := range extra {
		add(id)
	}
	return def, order, nil
}
