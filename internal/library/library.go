// Package library stores explicit bookmarks. It does no fetching, execution or memory ingestion.
package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/memory"
	db "github.com/vitacore/vitacore/internal/store/sqlcgen"
)

type Store struct {
	Pool   *pgxpool.Pool
	Tenant string
	Editor string
}

type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type entry struct {
	Path string `json:"path"`
	SHA  string `json:"sha256"`
	Size int    `json:"size"`
}

type Write struct {
	Action   string         `json:"action"`
	Code     string         `json:"code,omitempty"`
	Expected int32          `json:"expected_version,omitempty"`
	Target   int32          `json:"target_version,omitempty"`
	Patch    map[string]any `json:"patch,omitempty"`
	Files    []File         `json:"files,omitempty"`
}
type Query struct {
	Action     string `json:"action"`
	Code       string `json:"code,omitempty"`
	Query      string `json:"query,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Tag        string `json:"tag,omitempty"`
	Collection string `json:"collection,omitempty"`
	Status     string `json:"processing_status,omitempty"`
	Trashed    bool   `json:"trashed,omitempty"`
	Version    int32  `json:"version,omitempty"`
	Path       string `json:"path,omitempty"`
	Offset     int32  `json:"offset,omitempty"`
	Limit      int32  `json:"limit,omitempty"`
}
type Object = map[string]any

func relative(p string) bool {
	return len(p) <= 512 && p != "" && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsAny(p, "\\:\n\r\x00")
}

func validate(data Object) (string, error) {
	var terms []string
	for key, v := range data {
		switch key {
		case "tags", "collections":
			list, ok := v.([]any)
			if values, typed := v.([]string); typed {
				ok = true
				for _, str := range values {
					list = append(list, str)
				}
			}
			if !ok || len(list) > 32 {
				return "", fmt.Errorf("%s 需要字符串数组，最多 32 项", key)
			}
			for _, t := range list {
				s, ok := t.(string)
				if !ok || strings.TrimSpace(s) == "" || len(s) > 96 {
					return "", fmt.Errorf("%s 包含无效名称", key)
				}
				terms = append(terms, s)
			}
		case "metadata":
			if _, ok := v.(map[string]any); !ok {
				return "", errors.New("metadata 需要对象")
			}
		case "title", "kind", "url", "repository", "ref", "commit", "path", "license", "processing_status", "summary", "original", "notes", "usage", "description":
			s, ok := v.(string)
			if !ok {
				return "", fmt.Errorf("%s 需要字符串", key)
			}
			switch key {
			case "url", "repository":
				if s != "" {
					u, e := url.Parse(s)
					if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || len(s) > 2048 {
						return "", errors.New("请使用不含凭据的 HTTP(S) 地址")
					}
				}
			case "path":
				if s != "" && !relative(s) {
					return "", errors.New("需要仓库内相对路径")
				}
			case "processing_status":
				if s != "pending" && s != "organized" {
					return "", errors.New("整理状态必须为 pending 或 organized")
				}
			case "kind", "title":
				if strings.TrimSpace(s) == "" || len(s) > 512 {
					return "", fmt.Errorf("请填写有效的 %s", key)
				}
			}
			terms = append(terms, s)
		default:
			return "", fmt.Errorf("未知收藏字段 %q", key)
		}
	}
	return strings.Join(terms, "\n"), nil
}

func snapshot(files []File) ([]entry, error) {
	list := []entry{}
	seen := map[string]bool{}
	total := 0
	for _, f := range files {
		total += len(f.Content)
		if len(files) > 64 || total > 512<<10 || len(f.Content) > 128<<10 {
			return nil, errors.New("快照最多 64 个文件，单个 128 KiB，合计 512 KiB")
		}
		if !relative(f.Path) || seen[f.Path] || !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) {
			return nil, errors.New("需要路径唯一的 UTF-8 文本文件")
		}
		for _, s := range []string{f.Path, f.Content} {
			d := memory.Defense{}
			if _, n := d.RedactSecrets(s); n != 0 || d.StripInvisibleAndCDATA(s) != s {
				return nil, errors.New("快照含疑似密钥、隐藏字符或 CDATA，请检查后再保存")
			}
		}
		seen[f.Path] = true
		list = append(list, entry{f.Path, fmt.Sprintf("%x", sha256.Sum256([]byte(f.Content))), len(f.Content)})
	}
	return list, nil
}

var conflict = errors.New("收藏版本已变化，请重新读取并合并修改")

func (w Write) Validate() error {
	if !slices.Contains([]string{"save", "update", "organize", "snapshot", "trash", "restore"}, w.Action) {
		return errors.New("未知写操作")
	}
	create := w.Action == "save"
	if create && (w.Code != "" || w.Expected != 0) || !create && (w.Code == "" || w.Expected <= 0) {
		return errors.New("新建无需编号，编辑必须提供 code 和 expected_version")
	}
	if w.Target < 0 || (w.Target != 0 && w.Action != "restore") || (!create && (w.Files != nil) != (w.Action == "snapshot")) {
		return errors.New("检查 target_version 和 files，snapshot 需要完整文件列表")
	}
	if (w.Action == "restore" || w.Action == "trash") && len(w.Patch) > 0 || (create || w.Action == "update" || w.Action == "organize") && len(w.Patch) == 0 {
		return errors.New("请检查 patch 和操作类型")
	}
	if w.Action == "organize" {
		for k := range w.Patch {
			if k != "collections" && k != "tags" && k != "processing_status" {
				return errors.New("organize 仅整理标签、合集与状态")
			}
		}
	}

	if create && w.Patch["title"] == nil && w.Patch["url"] == nil && w.Patch["repository"] == nil {
		return errors.New("请填写标题或链接")
	}
	_, err := validate(w.Patch)
	return err
}

func (s Store) Write(ctx context.Context, w Write) (Object, error) {
	if s.Pool == nil {
		return nil, errors.New("收藏室数据库未连接")
	}
	if err := w.Validate(); err != nil {
		return nil, err
	}
	create := w.Action == "save"
	files, err := snapshot(w.Files)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(w.Patch)
	if err != nil {
		return nil, err
	}
	// Normalize typed slices and sanitize field values before persistence.
	var patch Object
	if err = json.Unmarshal(encoded, &patch); err != nil {
		return nil, err
	}
	for k, v := range patch {
		if str, ok := v.(string); ok {
			clean, n := (memory.Defense{}).CleanText(str)
			if n > 0 {
				return nil, errors.New("请先移除疑似密钥")
			}
			patch[k] = clean
		}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	data := Object{"kind": "other", "processing_status": "pending", "tags": []any{}, "collections": []any{}}
	manifest, _ := json.Marshal(files)
	if !create {
		row, e := q.LibraryItemAt(ctx, db.LibraryItemAtParams{TenantID: s.Tenant, Code: w.Code, Revision: w.Target})
		if e != nil {
			return nil, e
		}
		if w.Target == 0 && row.Version != w.Expected {
			return nil, conflict
		}
		if row.Trashed && w.Action != "restore" {
			return nil, errors.New("请先恢复收藏")
		}
		if err = json.Unmarshal(row.Data, &data); err != nil {
			return nil, err
		}
		if w.Files == nil {
			manifest = row.Manifest
		}
	}
	for k, v := range patch {
		data[k] = v
	}
	if kind, ok := data["kind"].(string); ok && (kind == "link" || kind == "script") {
		data["kind"] = "other"
	}
	if _, ok := data["title"]; !ok {
		data["title"] = data["url"]
		if data["title"] == nil || data["title"] == "" {
			data["title"] = data["repository"]
		}
	}
	search, err := validate(data)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(data)
	if err != nil || len(raw) > 256<<10 || strings.Contains(string(raw), `\u0000`) {
		return nil, errors.New("收藏内容无效或超过 256 KiB")
	}
	d := memory.Defense{}
	if _, n := d.RedactSecrets(string(raw)); n != 0 || d.StripInvisibleAndCDATA(string(raw)) != string(raw) {
		return nil, errors.New("请移除敏感或隐藏内容")
	}
	var result db.CreateLibraryItemRow
	if create {
		result, err = q.CreateLibraryItem(ctx, db.CreateLibraryItemParams{TenantID: s.Tenant, Data: raw, Manifest: manifest, SearchText: search, Editor: s.Editor})
	} else {
		row, e := q.UpdateLibraryItem(ctx, db.UpdateLibraryItemParams{TenantID: s.Tenant, Code: w.Code, Version: w.Expected, Data: raw, Manifest: manifest, SearchText: search, Editor: s.Editor, Trashed: w.Action == "trash"})
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, conflict
		}
		result, err = db.CreateLibraryItemRow(row), e
	}
	if err != nil {
		return nil, err
	}
	for i, f := range files {
		if err = q.AddLibraryBlob(ctx, db.AddLibraryBlobParams{TenantID: s.Tenant, Digest: f.SHA, Content: []byte(w.Files[i].Content)}); err != nil {
			return nil, err
		}
	}
	if err = q.RecordLibraryVersion(ctx, result.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return Object{"code": result.Code, "version": result.Version}, nil
}
