package library

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	db "github.com/vitacore/vitacore/internal/store/sqlcgen"
)

func (r Query) Validate() error {
	switch r.Action {
	case "get", "read_file", "history", "files":
		if r.Code == "" {
			return errors.New("需要收藏编号 code")
		}
		if r.Action == "read_file" && !relative(r.Path) {
			return errors.New("需要文件相对路径 path")
		}
	case "list", "search", "collections":
	default:
		return errors.New("未知查询操作")
	}
	if r.Offset < 0 || r.Limit < 0 || r.Version < 0 || len(r.Query) > 512 {
		return errors.New("分页、版本或查询长度无效")
	}
	return nil
}

func (s Store) Read(ctx context.Context, r Query) (Object, error) {
	if s.Pool == nil {
		return nil, errors.New("收藏室数据库未连接")
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	q := db.New(s.Pool)
	switch r.Action {
	case "list", "search":
		filters := Object{}
		if r.Tag != "" {
			filters["tags"] = []string{r.Tag}
		}
		if r.Collection != "" {
			filters["collections"] = []string{r.Collection}
		}
		if r.Status != "" {
			filters["processing_status"] = r.Status
		}
		if r.Kind != "" {
			filters["kind"] = r.Kind
		}
		filter, _ := json.Marshal(filters)
		pattern := strings.TrimSpace(r.Query)
		if pattern != "" {
			pattern = "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(pattern) + "%"
		}
		limit := min(r.Limit, 50)
		if limit == 0 {
			limit = 20
		}
		rows, err := q.SearchLibrary(ctx, db.SearchLibraryParams{TenantID: s.Tenant, Trashed: r.Trashed, Filters: filter, Pattern: pattern, PageStart: r.Offset, PageSize: limit + 1})
		if err != nil {
			return nil, err
		}
		items := []Object{}
		for _, row := range rows[:min(len(rows), int(limit))] {
			items = append(items, Object{"code": row.Code, "version": row.Version, "updated_at": row.UpdatedAt, "data": json.RawMessage(row.Data)})
		}
		return Object{"items": items, "more": len(rows) > int(limit)}, nil
	case "collections":
		list, err := q.LibraryCollections(ctx, db.LibraryCollectionsParams{TenantID: s.Tenant, Offset: r.Offset})
		return Object{"collections": list}, err
	case "history":
		list, err := q.LibraryHistory(ctx, db.LibraryHistoryParams{TenantID: s.Tenant, Code: r.Code, Offset: r.Offset})
		return Object{"history": list}, err
	case "get", "files", "read_file":
	default:
		return nil, errors.New("未知查询操作")
	}
	row, err := q.LibraryItemAt(ctx, db.LibraryItemAtParams{TenantID: s.Tenant, Code: r.Code, Revision: r.Version})
	if err != nil {
		return nil, err
	}
	var files []entry
	if err = json.Unmarshal(row.Manifest, &files); err != nil {
		return nil, err
	}
	result := Object{"code": row.Code, "version": row.Version, "trashed": row.Trashed, "files": files, "updated_at": row.UpdatedAt, "editor": row.Editor}
	if r.Action == "get" {
		result["data"] = json.RawMessage(row.Data)
	}
	if r.Action != "read_file" {
		return result, nil
	}
	for _, f := range files {
		if f.Path != r.Path {
			continue
		}
		b, err := q.GetLibraryBlob(ctx, db.GetLibraryBlobParams{TenantID: s.Tenant, Digest: f.SHA})
		if err != nil {
			return nil, err
		}
		chars := []rune(string(b))
		start := min(len(chars), int(r.Offset))
		count := min(16384, int(r.Limit))
		if count == 0 {
			count = 4096
		}
		end := min(len(chars), start+count)
		return Object{"content": string(chars[start:end]), "next_offset": end, "more": end < len(chars), "version": row.Version, "sha256": f.SHA}, nil
	}
	return nil, errors.New("此版本没有该文件")
}
