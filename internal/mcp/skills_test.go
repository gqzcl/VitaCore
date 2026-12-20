package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vitacore/vitacore/internal/core"
)

func connectSkillsClient(t *testing.T, server *Server) (context.Context, *mcp.ClientSession) {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	serverSession, err := server.mcpServer.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "skills-test-client", Version: "1.0.0"}, nil)
	if err := mcp.AddSendingCustomMethod[*ListSkillsParams, *ListSkillsResult](client, "skills/list"); err != nil {
		t.Fatalf("register skills/list: %v", err)
	}
	if err := mcp.AddSendingCustomMethod[*GetSkillParams, *GetSkillResult](client, "skills/get"); err != nil {
		t.Fatalf("register skills/get: %v", err)
	}
	if err := mcp.AddSendingCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](client, "resources/directory/read"); err != nil {
		t.Fatalf("register resources/directory/read: %v", err)
	}
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() {
		_ = clientSession.Close()
		_ = serverSession.Close()
	})
	return ctx, clientSession
}

func assertInvalidParams(t *testing.T, err error, context string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected JSON-RPC -32602 error, got nil", context)
	}
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("%s: expected *jsonrpc.Error, got %T (%v)", context, err, err)
	}
	if rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("%s: error code = %d, want %d (%v)", context, rpcErr.Code, jsonrpc.CodeInvalidParams, err)
	}
}

func TestSkillsExtensionCapabilitiesAndWireProtocol(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.MemoryAPIKey = "skills-mem-key"
	s := NewServer(deps)
	h := s.HTTPHandler()

	// Unauthenticated requests must be rejected.
	unauth := requestMCP(t, h, http.MethodPost, "/mcp", "", "",
		`{"jsonrpc":"2.0","id":1,"method":"skills/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		http.StatusUnauthorized)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated skills/list status = %d", unauth.Code)
	}

	// Verify server/discover advertises resources + io.modelcontextprotocol/skills with directoryRead: true.
	discoverReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":2,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`,
	))
	discoverReq.Header.Set("Content-Type", "application/json")
	discoverReq.Header.Set("Accept", "application/json, text/event-stream")
	discoverReq.Header.Set("Authorization", "Bearer skills-mem-key")
	discoverReq.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	discoverReq.Header.Set("Mcp-Method", "server/discover")
	discoverRec := httptest.NewRecorder()
	h.ServeHTTP(discoverRec, discoverReq)
	if discoverRec.Code != http.StatusOK {
		t.Fatalf("server/discover status = %d body = %s", discoverRec.Code, discoverRec.Body.String())
	}
	var discovered struct {
		Result struct {
			Capabilities struct {
				Resources  map[string]any            `json:"resources"`
				Extensions map[string]map[string]any `json:"extensions"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(discoverRec.Body.Bytes(), &discovered); err != nil {
		t.Fatalf("unmarshal server/discover: %v", err)
	}
	if discovered.Result.Capabilities.Resources == nil {
		t.Fatal("server/discover missing resources capability")
	}
	ext, ok := discovered.Result.Capabilities.Extensions[skillsExtensionID]
	if !ok || ext["directoryRead"] != true {
		t.Fatalf("server/discover skills extension = %+v", discovered.Result.Capabilities.Extensions)
	}

	// Verify initialize also advertises the extension capability.
	ctx, session := connectSkillsClient(t, s)
	initRes := session.InitializeResult()
	if initRes == nil || initRes.Capabilities == nil || initRes.Capabilities.Resources == nil {
		t.Fatalf("initialize capabilities missing resources: %+v", initRes)
	}
	initExt, ok := initRes.Capabilities.Extensions[skillsExtensionID].(map[string]any)
	if !ok || initExt["directoryRead"] != true {
		t.Fatalf("initialize skills extension = %#v", initRes.Capabilities.Extensions)
	}

	// Verify routing headers work for skills/get and resources/directory/read and reject mismatches.
	getBody := `{"jsonrpc":"2.0","id":3,"method":"skills/get","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"uri":"skill://vitacore/vitacore-memory/SKILL.md"}}`
	getReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(getBody))
	getReq.Header.Set("Content-Type", "application/json")
	getReq.Header.Set("Accept", "application/json, text/event-stream")
	getReq.Header.Set("Authorization", "Bearer skills-mem-key")
	getReq.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	getReq.Header.Set("Mcp-Method", "skills/get")
	getReq.Header.Set("Mcp-Name", "skill://vitacore/vitacore-memory/SKILL.md")
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("skills/get with routing headers status = %d body = %s", getRec.Code, getRec.Body.String())
	}
	var wireGet struct {
		Result GetSkillResult `json:"result"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &wireGet); err != nil {
		t.Fatalf("unmarshal skills/get: %v", err)
	}
	if wireGet.Result.ResultType != "complete" || wireGet.Result.TTLMs <= 0 || wireGet.Result.CacheScope != "private" {
		t.Fatalf("skills/get wire metadata = %+v", wireGet.Result)
	}

	mismatchReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(getBody))
	mismatchReq.Header.Set("Content-Type", "application/json")
	mismatchReq.Header.Set("Authorization", "Bearer skills-mem-key")
	mismatchReq.Header.Set("Mcp-Method", "skills/get")
	mismatchReq.Header.Set("Mcp-Name", "skill://vitacore/wrong/SKILL.md")
	mismatchRec := httptest.NewRecorder()
	h.ServeHTTP(mismatchRec, mismatchReq)
	if mismatchRec.Code != http.StatusBadRequest {
		t.Fatalf("skills/get mismatched Mcp-Name status = %d, want 400", mismatchRec.Code)
	}

	// Verify resources/read over HTTP for skill:// sets CacheScope=private and TTLMs>0.
	readBody := `{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"uri":"skill://vitacore/vitacore-memory/SKILL.md"}}`
	readReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(readBody))
	readReq.Header.Set("Content-Type", "application/json")
	readReq.Header.Set("Accept", "application/json, text/event-stream")
	readReq.Header.Set("Authorization", "Bearer skills-mem-key")
	readReq.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	readReq.Header.Set("Mcp-Method", "resources/read")
	readReq.Header.Set("Mcp-Name", "skill://vitacore/vitacore-memory/SKILL.md")
	readRec := httptest.NewRecorder()
	h.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("resources/read status = %d body = %s", readRec.Code, readRec.Body.String())
	}
	var wireRead struct {
		Result struct {
			ResultType string `json:"resultType"`
			TTLMs      int    `json:"ttlMs"`
			CacheScope string `json:"cacheScope"`
		} `json:"result"`
	}
	if err := json.Unmarshal(readRec.Body.Bytes(), &wireRead); err != nil {
		t.Fatalf("unmarshal resources/read: %v", err)
	}
	if wireRead.Result.ResultType != "complete" || wireRead.Result.TTLMs != skillCacheTTLMs || wireRead.Result.CacheScope != skillCacheScope {
		t.Fatalf("resources/read cacheable = %+v", wireRead.Result)
	}
	_ = ctx
}

func TestBuiltinSkillsConformanceAndVerification(t *testing.T) {
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	s := NewServer(deps)
	ctx, session := connectSkillsClient(t, s)

	listRes, err := mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{})
	if err != nil {
		t.Fatalf("skills/list failed: %v", err)
	}
	if listRes.ResultType != "complete" || listRes.TTLMs <= 0 || listRes.CacheScope != "private" {
		t.Fatalf("unexpected list metadata: %+v", listRes)
	}
	wantURIs := []string{
		"skill://vitacore/vitacore-kb/SKILL.md",
		"skill://vitacore/vitacore-memory/SKILL.md",
		"skill://vitacore/vitacore-practices/SKILL.md",
	}
	var gotURIs []string
	for _, sk := range listRes.Skills {
		gotURIs = append(gotURIs, sk.URI)
	}
	if !slices.Equal(gotURIs, wantURIs) {
		t.Fatalf("skills/list URIs = %v, want %v", gotURIs, wantURIs)
	}

	// Verify every listed skill against SEP-2640 manifest, digest, size, and frontmatter rules.
	for _, sk := range listRes.Skills {
		getRes, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: sk.URI})
		if err != nil {
			t.Fatalf("skills/get(%s) failed: %v", sk.URI, err)
		}
		if getRes.ResultType != "complete" || getRes.TTLMs <= 0 || getRes.CacheScope != "private" {
			t.Fatalf("skills/get(%s) metadata = %+v", sk.URI, getRes)
		}
		if !reflect.DeepEqual(getRes.Skill, sk) {
			t.Fatalf("skills/get(%s) mismatch:\nget = %+v\nlist = %+v", sk.URI, getRes.Skill, sk)
		}

		// Final <skill-path> segment must match frontmatter.name.
		trimmed := strings.TrimPrefix(sk.URI, skillURIScheme)
		trimmed = strings.TrimSuffix(trimmed, "/"+skillFileName)
		parts := strings.Split(trimmed, "/")
		if gotName, _ := sk.Frontmatter["name"].(string); gotName != parts[len(parts)-1] {
			t.Errorf("skill %s frontmatter.name = %q, want %q", sk.URI, gotName, parts[len(parts)-1])
		}

		seen := make(map[string]bool)
		sawSkillMD := false
		for _, res := range sk.Resources {
			if seen[res.URI] {
				t.Fatalf("duplicate resource URI %s in skill %s", res.URI, sk.URI)
			}
			seen[res.URI] = true
			if res.URI == sk.URI {
				sawSkillMD = true
			}

			readRes, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: res.URI})
			if err != nil {
				t.Fatalf("resources/read(%s) failed: %v", res.URI, err)
			}
			if len(readRes.Contents) != 1 {
				t.Fatalf("resources/read(%s) returned %d contents", res.URI, len(readRes.Contents))
			}
			content := readRes.Contents[0]
			var raw []byte
			if len(content.Blob) > 0 {
				raw = content.Blob
			} else {
				raw = []byte(content.Text)
			}
			if int64(len(raw)) != res.Size {
				t.Errorf("%s size = %d, manifest size = %d", res.URI, len(raw), res.Size)
			}
			sum := sha256.Sum256(raw)
			wantDigest := "sha256:" + hex.EncodeToString(sum[:])
			if res.Digest != wantDigest {
				t.Errorf("%s digest = %s, want %s", res.URI, res.Digest, wantDigest)
			}
			if res.URI == sk.URI {
				if content.MIMEType != "text/markdown" {
					t.Errorf("%s mimeType = %q, want text/markdown", res.URI, content.MIMEType)
				}
				parsedFM, _, _, err := parseSkillFrontmatter(raw)
				if err != nil {
					t.Fatalf("parse frontmatter of %s: %v", res.URI, err)
				}
				if !reflect.DeepEqual(parsedFM, sk.Frontmatter) {
					t.Errorf("frontmatter mismatch for %s:\nparsed = %#v\nentry = %#v", res.URI, parsedFM, sk.Frontmatter)
				}
			}
		}
		if !sawSkillMD {
			t.Errorf("skill %s resources missing SKILL.md entry", sk.URI)
		}
		if len(sk.Resources) < 2 {
			t.Errorf("built-in skill %s expected supporting reference files, got %d resources", sk.URI, len(sk.Resources))
		}
	}

	// Directory navigation via resources/directory/read.
	nsDir, err := mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore"})
	if err != nil {
		t.Fatalf("resources/directory/read(skill://vitacore): %v", err)
	}
	if nsDir.ResultType != "complete" || nsDir.TTLMs <= 0 || nsDir.CacheScope != "private" || len(nsDir.Resources) != 3 {
		t.Fatalf("skill://vitacore directory = %+v", nsDir)
	}
	for _, child := range nsDir.Resources {
		if child.MIMEType != directoryMIMEType || strings.HasSuffix(child.URI, "/") {
			t.Errorf("unexpected namespace child: %+v", child)
		}
	}

	skillDir, err := mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore/vitacore-memory"})
	if err != nil {
		t.Fatalf("resources/directory/read(skill://vitacore/vitacore-memory): %v", err)
	}
	if len(skillDir.Resources) != 2 {
		t.Fatalf("vitacore-memory dir children = %+v, want 2 (SKILL.md + references)", skillDir.Resources)
	}
	refDir, err := mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore/vitacore-memory/references"})
	if err != nil {
		t.Fatalf("resources/directory/read(references): %v", err)
	}
	if len(refDir.Resources) != 2 ||
		refDir.Resources[0].URI != "skill://vitacore/vitacore-memory/references/filesystem.md" ||
		refDir.Resources[1].URI != "skill://vitacore/vitacore-memory/references/memory-kinds.md" {
		t.Fatalf("references dir = %+v", refDir.Resources)
	}
	fsDoc, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://vitacore/vitacore-memory/references/filesystem.md"})
	if err != nil || len(fsDoc.Contents) != 1 || !strings.Contains(fsDoc.Contents[0].Text, "Virtual Markdown filesystem") {
		t.Fatalf("read filesystem reference failed: err=%v res=%+v", err, fsDoc)
	}

	// Error handling per SEP-2640 (-32602 Invalid params).
	_, err = mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://vitacore/does-not-exist/SKILL.md"})
	assertInvalidParams(t, err, "skills/get unknown")

	_, err = mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: ""})
	assertInvalidParams(t, err, "skills/get empty")

	_, err = mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore/vitacore-memory/SKILL.md"})
	assertInvalidParams(t, err, "resources/directory/read on file")

	_, err = mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore/vitacore-memory/"})
	assertInvalidParams(t, err, "resources/directory/read with trailing slash")

	_, err = mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://nonexistent"})
	assertInvalidParams(t, err, "resources/directory/read unknown")

	_, err = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://vitacore/vitacore-memory/missing.md"})
	assertInvalidParams(t, err, "resources/read unknown skill file")

	// VFS directory browsing via resources/directory/read.
	vfsDir, err := mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "vitacore://fs"})
	if err != nil {
		t.Fatalf("resources/directory/read(vitacore://fs): %v", err)
	}
	if vfsDir.TTLMs != 0 || vfsDir.CacheScope != "private" || len(vfsDir.Resources) != 2 {
		t.Fatalf("vitacore://fs dir = %+v", vfsDir)
	}
	if vfsDir.Resources[0].MIMEType != "text/markdown" || vfsDir.Resources[1].MIMEType != directoryMIMEType {
		t.Errorf("unexpected VFS MIME types: %+v", vfsDir.Resources)
	}
	_, err = mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
		ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "vitacore://fs/kb/"})
	assertInvalidParams(t, err, "resources/directory/read vfs trailing slash")

	_, err = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://vitacore/vitacore-memory"})
	assertInvalidParams(t, err, "resources/read directory URI")
}

func TestSkillsPaginationAndExternalDirectory(t *testing.T) {
	dir := t.TempDir()

	// 1. Valid custom skill with nested skill and binary asset.
	parentDir := filepath.Join(dir, "team", "deploy-check")
	nestedDir := filepath.Join(parentDir, "sub", "rollback")
	assetsDir := filepath.Join(parentDir, "assets")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	parentMD := "---\nname: deploy-check\ndescription: Verify deployment health\nlicense: MIT\n---\n\n# Deploy Check\n"
	nestedMD := "---\nname: rollback\ndescription: Roll back a faulty deployment\n---\n\n# Rollback\n"
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02}
	if err := os.WriteFile(filepath.Join(parentDir, "SKILL.md"), []byte(parentMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "SKILL.md"), []byte(nestedMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "badge.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	// Hidden file inside skill dir must be ignored.
	if err := os.WriteFile(filepath.Join(parentDir, ".secret"), []byte("do-not-expose"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Invalid skill (mismatched name) must be skipped cleanly.
	badDir := filepath.Join(dir, "wrong-dir")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "SKILL.md"), []byte("---\nname: other-name\ndescription: Bad\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Symlink pointing outside PAVO_SKILLS_DIR must never be exposed.
	outsideFile := filepath.Join(t.TempDir(), "escape.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(parentDir, "escape.txt"))

	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.SkillsDir = dir
	s := NewServer(deps)
	s.skillsPageSize = 2 // Exercise multi-page pagination.
	s.skills.pageSize = 2

	ctx, session := connectSkillsClient(t, s)

	// Paginate through skills/list.
	var all []Skill
	cursor := ""
	pages := 0
	for {
		res, err := mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{Cursor: cursor})
		if err != nil {
			t.Fatalf("skills/list page %d: %v", pages, err)
		}
		all = append(all, res.Skills...)
		pages++
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	if pages < 3 {
		t.Fatalf("expected >= 3 pages with pageSize=2, got %d (%d skills)", pages, len(all))
	}
	// Expect 3 built-in + deploy-check + nested rollback = 5 skills.
	if len(all) != 5 {
		t.Fatalf("got %d skills, want 5: %+v", len(all), all)
	}

	// Verify invalid cursor returns -32602.
	_, err := mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{Cursor: "not-valid!!!"})
	assertInvalidParams(t, err, "skills/list invalid cursor")

	// Verify parent skill includes nested SKILL.md and binary PNG, excludes .secret and symlink.
	parentRes, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://team/deploy-check/SKILL.md"})
	if err != nil {
		t.Fatalf("skills/get parent: %v", err)
	}
	if parentRes.Skill.Frontmatter["license"] != "MIT" {
		t.Fatalf("verbatim frontmatter missing license: %#v", parentRes.Skill.Frontmatter)
	}
	var parentResURIs []string
	var pngEntry SkillResource
	for _, r := range parentRes.Skill.Resources {
		parentResURIs = append(parentResURIs, r.URI)
		if strings.HasSuffix(r.URI, "badge.png") {
			pngEntry = r
		}
	}
	wantParentURIs := []string{
		"skill://team/deploy-check/SKILL.md",
		"skill://team/deploy-check/assets/badge.png",
		"skill://team/deploy-check/sub/rollback/SKILL.md",
	}
	if !slices.Equal(parentResURIs, wantParentURIs) {
		t.Fatalf("parent skill resources = %v, want %v", parentResURIs, wantParentURIs)
	}

	// Verify binary resource returns exact Blob matching size & digest.
	pngRead, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: pngEntry.URI})
	if err != nil {
		t.Fatalf("read badge.png: %v", err)
	}
	if len(pngRead.Contents) != 1 || pngRead.Contents[0].MIMEType != "image/png" || !slices.Equal(pngRead.Contents[0].Blob, pngBytes) {
		t.Fatalf("badge.png content = %+v", pngRead.Contents)
	}
	sum := sha256.Sum256(pngBytes)
	if pngEntry.Size != int64(len(pngBytes)) || pngEntry.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
		t.Fatalf("badge.png manifest = %+v", pngEntry)
	}

	// Verify nested skill is also independently retrievable via skills/get.
	nestedRes, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://team/deploy-check/sub/rollback/SKILL.md"})
	if err != nil {
		t.Fatalf("skills/get nested: %v", err)
	}
	if nestedRes.Skill.Frontmatter["name"] != "rollback" || len(nestedRes.Skill.Resources) != 1 {
		t.Fatalf("nested skill = %+v", nestedRes.Skill)
	}

	// Verify directory pagination works on skill://vitacore (3 children, pageSize=2 -> 2 pages).
	var dirChildren []*mcp.Resource
	dirCursor := ""
	dirPages := 0
	for {
		dRes, err := mcp.CallCustomMethod[*ReadResourceDirectoryParams, *ReadResourceDirectoryResult](
			ctx, session, "resources/directory/read", &ReadResourceDirectoryParams{URI: "skill://vitacore", Cursor: dirCursor})
		if err != nil {
			t.Fatalf("directory read page %d: %v", dirPages, err)
		}
		dirChildren = append(dirChildren, dRes.Resources...)
		dirPages++
		if dRes.NextCursor == "" {
			break
		}
		dirCursor = dRes.NextCursor
	}
	if dirPages != 2 || len(dirChildren) != 3 {
		t.Fatalf("directory pagination: pages=%d children=%d", dirPages, len(dirChildren))
	}
}

func TestSkillsHotReloadWithoutRestart(t *testing.T) {
	skillsDir := filepath.Join(t.TempDir(), "hot-skills") // Does not exist yet at startup.
	deps, _, _ := testDependencies(core.TrustAssistantDerived)
	deps.Config.SkillsDir = skillsDir
	s := NewServer(deps)
	ctx, session := connectSkillsClient(t, s)

	// 1. Starts cleanly with only the 3 built-in skills even when PAVO_SKILLS_DIR doesn't exist yet.
	listRes, err := mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{})
	if err != nil || len(listRes.Skills) != 3 {
		t.Fatalf("initial skills/list = %d (%v), want 3", len(listRes.Skills), err)
	}

	// 2. Create directory and add a new custom skill — picked up immediately with no restart.
	helperDir := filepath.Join(skillsDir, "my-helper")
	if err := os.MkdirAll(helperDir, 0o755); err != nil {
		t.Fatal(err)
	}
	v1 := "---\nname: my-helper\ndescription: First version\n---\n\n# V1\n"
	helperFile := filepath.Join(helperDir, "SKILL.md")
	if err := os.WriteFile(helperFile, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}

	getV1, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://my-helper/SKILL.md"})
	if err != nil {
		t.Fatalf("skills/get after add failed: %v", err)
	}
	if getV1.Skill.Frontmatter["description"] != "First version" || getV1.Skill.Resources[0].Size != int64(len(v1)) {
		t.Fatalf("unexpected v1 skill: %+v", getV1.Skill)
	}
	readV1, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://my-helper/SKILL.md"})
	if err != nil || readV1.Contents[0].Text != v1 {
		t.Fatalf("resources/read v1 = %+v (%v)", readV1, err)
	}

	// 3. Edit the skill in place — digest, frontmatter, and read bytes update automatically.
	v2 := "---\nname: my-helper\ndescription: Second version updated\n---\n\n# V2 updated body\n"
	if err := os.WriteFile(helperFile, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(helperFile, future, future)

	getV2, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://my-helper/SKILL.md"})
	if err != nil {
		t.Fatalf("skills/get after edit failed: %v", err)
	}
	if getV2.Skill.Frontmatter["description"] != "Second version updated" || getV2.Skill.Resources[0].Digest == getV1.Skill.Resources[0].Digest {
		t.Fatalf("skill did not hot-reload on edit: v1=%+v v2=%+v", getV1.Skill, getV2.Skill)
	}
	readV2, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://my-helper/SKILL.md"})
	if err != nil || readV2.Contents[0].Text != v2 {
		t.Fatalf("resources/read v2 = %+v (%v)", readV2, err)
	}
	sumV2 := sha256.Sum256([]byte(v2))
	if getV2.Skill.Resources[0].Digest != "sha256:"+hex.EncodeToString(sumV2[:]) {
		t.Fatalf("v2 digest mismatch: %+v", getV2.Skill.Resources[0])
	}

	// 4. Override a built-in skill, then remove the override to confirm clean fallback to built-in.
	overrideDir := filepath.Join(skillsDir, "vitacore", "vitacore-memory")
	if err := os.MkdirAll(overrideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	overrideMD := "---\nname: vitacore-memory\ndescription: Custom local memory workflow\n---\n\n# Custom\n"
	if err := os.WriteFile(filepath.Join(overrideDir, "SKILL.md"), []byte(overrideMD), 0o644); err != nil {
		t.Fatal(err)
	}
	overridden, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://vitacore/vitacore-memory/SKILL.md"})
	if err != nil || overridden.Skill.Frontmatter["description"] != "Custom local memory workflow" || len(overridden.Skill.Resources) != 1 {
		t.Fatalf("override not applied cleanly: %+v (%v)", overridden, err)
	}
	if err := os.RemoveAll(filepath.Join(skillsDir, "vitacore")); err != nil {
		t.Fatal(err)
	}
	restored, err := mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://vitacore/vitacore-memory/SKILL.md"})
	if err != nil || len(restored.Skill.Resources) != 3 || restored.Skill.Frontmatter["description"] == "Custom local memory workflow" {
		t.Fatalf("built-in skill not restored after removing override: %+v (%v)", restored, err)
	}

	// 5. Concurrent reads during writes must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, _ = mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{})
				_, _ = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://my-helper/SKILL.md"})
			}
		}()
	}
	for i := 0; i < 5; i++ {
		body := "---\nname: my-helper\ndescription: Concurrent update\n---\n\n# " + strings.Repeat("x", i+1) + "\n"
		_ = os.WriteFile(helperFile, []byte(body), 0o644)
	}
	wg.Wait()

	// 6. Delete custom skill — disappears immediately.
	if err := os.RemoveAll(helperDir); err != nil {
		t.Fatal(err)
	}
	_, err = mcp.CallCustomMethod[*GetSkillParams, *GetSkillResult](ctx, session, "skills/get", &GetSkillParams{URI: "skill://my-helper/SKILL.md"})
	assertInvalidParams(t, err, "skills/get after delete")
	finalList, err := mcp.CallCustomMethod[*ListSkillsParams, *ListSkillsResult](ctx, session, "skills/list", &ListSkillsParams{})
	if err != nil || len(finalList.Skills) != 3 {
		t.Fatalf("final skills/list = %d (%v), want 3", len(finalList.Skills), err)
	}
}
