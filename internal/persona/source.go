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
	RelationshipStance string `json:"relationship_stance"`
}

type immutableRule struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Statement string `json:"statement"`
}

type modeConfig struct {
	Label              string   `json:"label"`
	StyleDirective     string   `json:"style_directive"`
	TildeAllowed       bool     `json:"tilde_allowed"`
	PlayfulSelfAllowed bool     `json:"playful_self_allowed"`
	MaxWarmth          float64  `json:"max_warmth"`
	AllowedDomains     []string `json:"allowed_domains"`
	BlockedDomains     []string `json:"blocked_domains"`
}

type styleAnchor struct {
	ID                string           `json:"id"`
	Mode              core.PersonaMode `json:"mode_tag"`
	TopicTags         []string         `json:"topic_tags"`
	Static            bool             `json:"is_static_prefix"`
	AAnchor           bool             `json:"is_a_anchor_pair"`
	UserUtterance     string           `json:"user_utterance"`
	AssistantExemplar string           `json:"assistant_exemplar"`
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
	documents personaDocuments
	commitSHA string
	hash      string
	personaID string
	schema    string
	identity  identity
	rules     []immutableRule
	modes     map[core.PersonaMode]modeConfig
	anchors   []styleAnchor
	patches   []modelPatch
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
	return newSnapshot(docs, commitSHA)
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
			Items map[core.PersonaMode]modeConfig `json:"modes"`
		} `json:"modes"`
		Anchors struct {
			Items []styleAnchor `json:"anchors"`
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
	if len(parsed.Rules.Items) == 0 || parsed.Anchors.Items == nil || parsed.Patches.Items == nil {
		return nil, fmt.Errorf("persona snapshot requires rules, anchors and patches lists")
	}
	for _, mode := range []core.PersonaMode{core.ModeCasualChat, core.ModeWorkEngineering, core.ModeWorkAnalysis, core.ModeIncognito} {
		if parsed.Modes.Items[mode].StyleDirective == "" {
			return nil, fmt.Errorf("missing style directive for persona mode %q", mode)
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
	return &snapshot{
		documents: docs, commitSHA: commitSHA, hash: fmt.Sprintf("%x", sha256.Sum256(canonical)),
		personaID: parsed.IR.PersonaID, schema: parsed.IR.Schema, identity: parsed.IR.Identity,
		rules: parsed.Rules.Items, modes: parsed.Modes.Items, anchors: parsed.Anchors.Items, patches: parsed.Patches.Items,
	}, nil
}
