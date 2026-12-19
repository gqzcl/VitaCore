package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gopkg.in/yaml.v3"
)

//go:embed skillsdata
var builtinSkillsFS embed.FS

const (
	skillsExtensionID  = "io.modelcontextprotocol/skills"
	skillURIScheme     = "skill://"
	skillFileName      = "SKILL.md"
	directoryMIMEType  = "inode/directory"
	skillCacheTTLMs    = 300000
	skillCacheScope    = "private"
	defaultSkillPage   = 50
	maxSkillFiles      = 512
	maxSkillTotalBytes = 16 * 1024 * 1024
)

var (
	skillNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	regNamePattern   = regexp.MustCompile(`^[A-Za-z0-9._~!$&'()*+,;=-]+$`)
)

// SkillResource describes a file belonging to an Agent Skill with its SHA-256 digest and raw byte length.
type SkillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// Skill is a SEP-2640 skill entry returned by skills/list and skills/get.
type Skill struct {
	URI         string          `json:"uri"`
	Frontmatter map[string]any  `json:"frontmatter"`
	Resources   []SkillResource `json:"resources"`
	Meta        mcp.Meta        `json:"_meta,omitempty"`
}

// ListSkillsParams holds parameters for the skills/list extension method.
type ListSkillsParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

// ListSkillsResult is the wire response for skills/list.
type ListSkillsResult struct {
	mcp.ResultBase
	ResultType string  `json:"resultType"`
	Skills     []Skill `json:"skills"`
	NextCursor string  `json:"nextCursor,omitempty"`
	TTLMs      int     `json:"ttlMs"`
	CacheScope string  `json:"cacheScope"`
}

// GetSkillParams holds parameters for the skills/get extension method.
type GetSkillParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

// GetSkillResult is the wire response for skills/get.
type GetSkillResult struct {
	mcp.ResultBase
	ResultType string `json:"resultType"`
	Skill      Skill  `json:"skill"`
	TTLMs      int    `json:"ttlMs"`
	CacheScope string `json:"cacheScope"`
}

// ReadResourceDirectoryParams holds parameters for the resources/directory/read extension method.
type ReadResourceDirectoryParams struct {
	mcp.ParamsBase
	URI    string `json:"uri"`
	Cursor string `json:"cursor,omitempty"`
}

// ReadResourceDirectoryResult is the wire response for resources/directory/read.
type ReadResourceDirectoryResult struct {
	mcp.ResultBase
	ResultType string          `json:"resultType"`
	Resources  []*mcp.Resource `json:"resources"`
	NextCursor string          `json:"nextCursor,omitempty"`
	TTLMs      int             `json:"ttlMs"`
	CacheScope string          `json:"cacheScope"`
}

type skillFile struct {
	URI         string
	Name        string
	Description string
	MIMEType    string
	Data        []byte
	IsText      bool
	Digest      string
	Size        int64
}

type loadedSkill struct {
	entry Skill
	files []skillFile
}

type skillCatalog struct {
	skills     []Skill
	skillsByID map[string]Skill
	filesByURI map[string]skillFile
	dirsByURI  map[string][]*mcp.Resource
	pageSize   int
}

func (s *Server) registerSkills() {
	s.builtinSkills = loadBuiltinSkills()
	s.skillsDir = strings.TrimSpace(s.deps.Config.SkillsDir)
	s.skillsPageSize = defaultSkillPage
	s.skills, s.skillsFingerprint = s.buildSkillCatalog(s.skillsDir)
	if err := mcp.AddReceivingCustomMethod(s.mcpServer, "skills/list", s.listSkills); err != nil {
		panic(err)
	}
	if err := mcp.AddReceivingCustomMethod(s.mcpServer, "skills/get", s.getSkill); err != nil {
		panic(err)
	}
	if err := mcp.AddReceivingCustomMethod(s.mcpServer, "resources/directory/read", s.readResourceDirectory); err != nil {
		panic(err)
	}
}

func (s *Server) skillCacheTTL() int {
	if s.skillsDir != "" {
		return 0
	}
	return skillCacheTTLMs
}

func (s *Server) skillCatalog() *skillCatalog {
	s.skillsMu.RLock()
	dir := s.skillsDir
	cached := s.skills
	cachedFP := s.skillsFingerprint
	s.skillsMu.RUnlock()

	if dir == "" {
		if cached == nil {
			return newSkillCatalog(nil, defaultSkillPage)
		}
		return cached
	}

	fp := fingerprintSkillsDir(dir)
	if cached != nil && fp == cachedFP {
		return cached
	}

	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	if s.skills != nil && fp == s.skillsFingerprint {
		return s.skills
	}
	next, builtFP := s.buildSkillCatalog(dir)
	s.skills = next
	s.skillsFingerprint = builtFP
	return next
}

func loadBuiltinSkills() map[string]loadedSkill {
	sub, err := fs.Sub(builtinSkillsFS, "skillsdata")
	if err != nil {
		return map[string]loadedSkill{}
	}
	return scanSkillsFS(sub)
}

func (s *Server) buildSkillCatalog(extraDir string) (*skillCatalog, string) {
	merged := make(map[string]loadedSkill, len(s.builtinSkills))
	maps.Copy(merged, s.builtinSkills)
	fp := ""
	if extraDir != "" {
		var extra map[string]loadedSkill
		extra, fp = scanExternalSkillsDir(extraDir)
		maps.Copy(merged, extra)
	}
	pageSize := s.skillsPageSize
	if pageSize <= 0 {
		pageSize = defaultSkillPage
	}
	return newSkillCatalog(merged, pageSize), fp
}

func fingerprintSkillsDir(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "unreadable:" + err.Error()
	}
	defer root.Close()
	return hashDirMetadata(root.FS())
}

func scanExternalSkillsDir(dir string) (map[string]loadedSkill, string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("skipping PAVO_SKILLS_DIR: unable to open directory", "dir", dir, "err", err)
		}
		return nil, "unreadable:" + err.Error()
	}
	defer root.Close()
	rfs := root.FS()
	// Hash metadata before and after scanning so any concurrent write forces a refresh on the next read.
	fpBefore := hashDirMetadata(rfs)
	loaded := scanSkillsFS(rfs)
	fpAfter := hashDirMetadata(rfs)
	if fpBefore != fpAfter {
		return loaded, "dirty:" + fpAfter
	}
	return loaded, fpBefore
}

func hashDirMetadata(root fs.FS) string {
	h := sha256.New()
	_ = fs.WalkDir(root, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || rel == "." {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		fmt.Fprintf(h, "%s|%t|%d|%d\n", rel, d.IsDir(), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func scanSkillsFS(root fs.FS) map[string]loadedSkill {
	found := make(map[string]loadedSkill)
	var skillDirs []string

	_ = fs.WalkDir(root, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() && name == skillFileName {
			dir := path.Dir(rel)
			if dir != "." && dir != "" {
				skillDirs = append(skillDirs, dir)
			}
		}
		return nil
	})

	slices.Sort(skillDirs)
	for _, skillDir := range skillDirs {
		sk, err := loadOneSkill(root, skillDir)
		if err != nil {
			slog.Warn("skipping invalid Agent Skill", "path", skillDir, "err", err)
			continue
		}
		found[sk.entry.URI] = sk
	}
	return found
}

func loadOneSkill(root fs.FS, skillDir string) (loadedSkill, error) {
	segments := strings.Split(skillDir, "/")
	if len(segments) == 0 {
		return loadedSkill{}, errors.New("empty skill path")
	}
	if !regNamePattern.MatchString(segments[0]) {
		return loadedSkill{}, fmt.Errorf("invalid authority segment %q", segments[0])
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return loadedSkill{}, fmt.Errorf("invalid skill path segment %q", seg)
		}
	}
	dirName := segments[len(segments)-1]

	skillMDPath := path.Join(skillDir, skillFileName)
	skillMDBytes, err := fs.ReadFile(root, skillMDPath)
	if err != nil {
		return loadedSkill{}, fmt.Errorf("read %s: %w", skillFileName, err)
	}
	fm, name, description, err := parseSkillFrontmatter(skillMDBytes)
	if err != nil {
		return loadedSkill{}, err
	}
	if name != dirName {
		return loadedSkill{}, fmt.Errorf("frontmatter name %q must match parent directory %q", name, dirName)
	}

	var files []skillFile
	var totalBytes int64
	err = fs.WalkDir(root, skillDir, func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel != skillDir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if len(files) >= maxSkillFiles {
			return fmt.Errorf("skill exceeds maximum %d files", maxSkillFiles)
		}
		raw, readErr := fs.ReadFile(root, rel)
		if readErr != nil {
			return readErr
		}
		size := int64(len(raw))
		totalBytes += size
		if totalBytes > maxSkillTotalBytes {
			return fmt.Errorf("skill exceeds maximum %d bytes", maxSkillTotalBytes)
		}
		uri := skillURIScheme + rel
		mimeType, isText := detectSkillMIME(rel, raw)
		desc := ""
		if rel == skillMDPath {
			desc = description
		}
		sum := sha256.Sum256(raw)
		files = append(files, skillFile{
			URI:         uri,
			Name:        path.Base(rel),
			Description: desc,
			MIMEType:    mimeType,
			Data:        raw,
			IsText:      isText,
			Digest:      "sha256:" + hex.EncodeToString(sum[:]),
			Size:        size,
		})
		return nil
	})
	if err != nil {
		return loadedSkill{}, err
	}

	skillURI := skillURIScheme + skillMDPath
	slices.SortFunc(files, func(a, b skillFile) int {
		if a.URI == skillURI {
			return -1
		}
		if b.URI == skillURI {
			return 1
		}
		return strings.Compare(a.URI, b.URI)
	})

	manifest := make([]SkillResource, 0, len(files))
	for _, f := range files {
		manifest = append(manifest, SkillResource{
			URI:    f.URI,
			Digest: f.Digest,
			Size:   f.Size,
		})
	}
	return loadedSkill{
		entry: Skill{
			URI:         skillURI,
			Frontmatter: fm,
			Resources:   manifest,
		},
		files: files,
	}, nil
}

func newSkillCatalog(merged map[string]loadedSkill, pageSize int) *skillCatalog {
	if pageSize <= 0 {
		pageSize = defaultSkillPage
	}
	cat := &skillCatalog{
		skills:     make([]Skill, 0, len(merged)),
		skillsByID: make(map[string]Skill, len(merged)),
		filesByURI: make(map[string]skillFile),
		dirsByURI:  make(map[string][]*mcp.Resource),
		pageSize:   pageSize,
	}

	dirEntries := make(map[string]map[string]*mcp.Resource)
	addDirChild := func(dirURI string, child *mcp.Resource) {
		children := dirEntries[dirURI]
		if children == nil {
			children = make(map[string]*mcp.Resource)
			dirEntries[dirURI] = children
		}
		if existing, ok := children[child.URI]; !ok || (existing.Description == "" && child.Description != "") {
			children[child.URI] = child
		}
	}

	uris := slices.Sorted(maps.Keys(merged))
	for _, uri := range uris {
		sk := merged[uri]
		cat.skills = append(cat.skills, sk.entry)
		cat.skillsByID[uri] = sk.entry
		for _, f := range sk.files {
			cat.filesByURI[f.URI] = f
			rel := strings.TrimPrefix(f.URI, skillURIScheme)
			parent := path.Dir(rel)
			if parent == "." || parent == "" {
				continue
			}
			addDirChild(skillURIScheme+parent, &mcp.Resource{
				URI:         f.URI,
				Name:        f.Name,
				Description: f.Description,
				MIMEType:    f.MIMEType,
			})
			for cur := parent; strings.Contains(cur, "/"); {
				up := path.Dir(cur)
				addDirChild(skillURIScheme+up, &mcp.Resource{
					URI:      skillURIScheme + cur,
					Name:     path.Base(cur),
					MIMEType: directoryMIMEType,
				})
				cur = up
			}
		}
	}

	for dirURI, childMap := range dirEntries {
		children := make([]*mcp.Resource, 0, len(childMap))
		for _, childURI := range slices.Sorted(maps.Keys(childMap)) {
			children = append(children, childMap[childURI])
		}
		cat.dirsByURI[dirURI] = children
	}
	return cat
}

func parseSkillFrontmatter(raw []byte) (map[string]any, string, string, error) {
	front, ok := extractYAMLFrontmatter(raw)
	if !ok {
		return nil, "", "", errors.New("SKILL.md must begin with YAML frontmatter delimited by ---")
	}
	var decoded any
	if err := yaml.Unmarshal(front, &decoded); err != nil {
		return nil, "", "", fmt.Errorf("parse YAML frontmatter: %w", err)
	}
	normalized, ok := normalizeYAMLValue(decoded).(map[string]any)
	if !ok || normalized == nil {
		return nil, "", "", errors.New("SKILL.md frontmatter must be a YAML mapping")
	}
	name, _ := normalized["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 || !skillNamePattern.MatchString(name) {
		return nil, "", "", fmt.Errorf("invalid frontmatter name %q", name)
	}
	desc, _ := normalized["description"].(string)
	if strings.TrimSpace(desc) == "" || len(desc) > 1024 {
		return nil, "", "", errors.New("frontmatter description must be a non-empty string (<= 1024 chars)")
	}
	return normalized, name, desc, nil
}

func extractYAMLFrontmatter(raw []byte) ([]byte, bool) {
	var rest []byte
	switch {
	case bytes.HasPrefix(raw, []byte("---\n")):
		rest = raw[4:]
	case bytes.HasPrefix(raw, []byte("---\r\n")):
		rest = raw[5:]
	default:
		return nil, false
	}
	offset := 0
	for offset <= len(rest) {
		lineEnd := bytes.IndexByte(rest[offset:], '\n')
		var line []byte
		nextOffset := len(rest)
		if lineEnd < 0 {
			line = rest[offset:]
		} else {
			line = rest[offset : offset+lineEnd]
			nextOffset = offset + lineEnd + 1
		}
		trimmed := bytes.TrimSuffix(line, []byte("\r"))
		if bytes.Equal(trimmed, []byte("---")) {
			return rest[:offset], true
		}
		if lineEnd < 0 {
			break
		}
		offset = nextOffset
	}
	return nil, false
}

func normalizeYAMLValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeYAMLValue(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeYAMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeYAMLValue(item)
		}
		return out
	default:
		return v
	}
}

func detectSkillMIME(filePath string, raw []byte) (string, bool) {
	ext := strings.ToLower(path.Ext(filePath))
	validUTF8 := utf8.Valid(raw)
	switch ext {
	case ".md", ".markdown":
		return "text/markdown", validUTF8
	case ".txt":
		return "text/plain", validUTF8
	case ".json":
		return "application/json", validUTF8
	case ".yaml", ".yml":
		return "application/yaml", validUTF8
	case ".toml":
		return "application/toml", validUTF8
	case ".sh":
		return "text/x-shellscript", validUTF8
	case ".py":
		return "text/x-python", validUTF8
	case ".js", ".mjs":
		return "text/javascript", validUTF8
	case ".ts":
		return "text/typescript", validUTF8
	case ".go":
		return "text/x-go", validUTF8
	case ".sql":
		return "application/sql", validUTF8
	case ".xml":
		return "application/xml", validUTF8
	case ".html", ".htm":
		return "text/html", validUTF8
	case ".css":
		return "text/css", validUTF8
	case ".csv":
		return "text/csv", validUTF8
	case ".svg":
		return "image/svg+xml", validUTF8
	case ".png":
		return "image/png", false
	case ".jpg", ".jpeg":
		return "image/jpeg", false
	case ".pdf":
		return "application/pdf", false
	}
	if guessed := mime.TypeByExtension(ext); guessed != "" {
		base, _, _ := strings.Cut(guessed, ";")
		base = strings.TrimSpace(base)
		isText := strings.HasPrefix(base, "text/") || base == "application/json" || base == "application/xml"
		return base, isText && validUTF8
	}
	if validUTF8 {
		return "text/plain", true
	}
	return "application/octet-stream", false
}

func cloneSkill(in Skill) Skill {
	out := Skill{
		URI:         in.URI,
		Frontmatter: normalizeYAMLValue(in.Frontmatter).(map[string]any),
		Resources:   slices.Clone(in.Resources),
	}
	if in.Meta != nil {
		out.Meta = maps.Clone(in.Meta)
	}
	return out
}

func decodePageCursor(cursor string, total int) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, invalidParamsError("invalid pagination cursor")
	}
	offset, err := strconv.Atoi(string(raw))
	if err != nil || offset < 0 || offset > total {
		return 0, invalidParamsError("invalid pagination cursor")
	}
	return offset, nil
}

func encodePageCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func invalidParamsError(message string) error {
	return &jsonrpc.Error{
		Code:    jsonrpc.CodeInvalidParams,
		Message: message,
	}
}

func (s *Server) listSkills(_ context.Context, _ *mcp.ServerSession, params *ListSkillsParams) (*ListSkillsResult, error) {
	cat := s.skillCatalog()
	cursor := ""
	if params != nil {
		cursor = params.Cursor
	}
	offset, err := decodePageCursor(cursor, len(cat.skills))
	if err != nil {
		return nil, err
	}
	pageSize := cat.pageSize
	if pageSize <= 0 {
		pageSize = defaultSkillPage
	}
	end := min(offset+pageSize, len(cat.skills))
	items := make([]Skill, 0, end-offset)
	for _, sk := range cat.skills[offset:end] {
		items = append(items, cloneSkill(sk))
	}
	nextCursor := ""
	if end < len(cat.skills) {
		nextCursor = encodePageCursor(end)
	}
	return &ListSkillsResult{
		ResultType: "complete",
		Skills:     items,
		NextCursor: nextCursor,
		TTLMs:      s.skillCacheTTL(),
		CacheScope: skillCacheScope,
	}, nil
}

func (s *Server) getSkill(_ context.Context, _ *mcp.ServerSession, params *GetSkillParams) (*GetSkillResult, error) {
	uri := ""
	if params != nil {
		uri = strings.TrimSpace(params.URI)
	}
	if uri == "" {
		return nil, invalidParamsError("uri is required")
	}
	sk, ok := s.skillCatalog().skillsByID[uri]
	if !ok {
		return nil, invalidParamsError(fmt.Sprintf("No skill is served at %s", uri))
	}
	return &GetSkillResult{
		ResultType: "complete",
		Skill:      cloneSkill(sk),
		TTLMs:      s.skillCacheTTL(),
		CacheScope: skillCacheScope,
	}, nil
}

func (s *Server) readResourceDirectory(ctx context.Context, _ *mcp.ServerSession, params *ReadResourceDirectoryParams) (*ReadResourceDirectoryResult, error) {
	uri := ""
	cursor := ""
	if params != nil {
		uri = strings.TrimSpace(params.URI)
		cursor = params.Cursor
	}
	if uri == "" {
		return nil, invalidParamsError("uri is required")
	}
	if uri == vfsRootURI || strings.HasPrefix(uri, vfsResourcePrefix) {
		return s.readVFSDirectory(ctx, uri, cursor)
	}
	cat := s.skillCatalog()
	children, ok := cat.dirsByURI[uri]
	if !ok {
		return nil, invalidParamsError(fmt.Sprintf("%s is not a directory resource", uri))
	}
	offset, err := decodePageCursor(cursor, len(children))
	if err != nil {
		return nil, err
	}
	pageSize := cat.pageSize
	if pageSize <= 0 {
		pageSize = defaultSkillPage
	}
	end := min(offset+pageSize, len(children))
	items := make([]*mcp.Resource, 0, end-offset)
	for _, child := range children[offset:end] {
		cloned := *child
		items = append(items, &cloned)
	}
	nextCursor := ""
	if end < len(children) {
		nextCursor = encodePageCursor(end)
	}
	return &ReadResourceDirectoryResult{
		ResultType: "complete",
		Resources:  items,
		NextCursor: nextCursor,
		TTLMs:      s.skillCacheTTL(),
		CacheScope: skillCacheScope,
	}, nil
}

func (s *Server) skillResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI
	file, ok := s.skillCatalog().filesByURI[uri]
	if !ok {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	content := &mcp.ResourceContents{
		URI:      file.URI,
		MIMEType: file.MIMEType,
	}
	if file.IsText {
		content.Text = string(file.Data)
	} else {
		content.Blob = slices.Clone(file.Data)
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{content},
	}, nil
}
