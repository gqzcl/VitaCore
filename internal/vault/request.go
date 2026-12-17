package vault

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Request struct {
	Operation    string `json:"operation" jsonschema:"list, add, open, github or status. Never include a credential."`
	Alias        string `json:"alias,omitempty" jsonschema:"Exact opt-in public label from list, for open or github only."`
	Ticket       string `json:"ticket,omitempty" jsonschema:"Opaque request ID for status only."`
	HasWorkTools bool   `json:"has_work_tools,omitempty"`
}
type Response struct {
	Status  string   `json:"status"`
	URL     string   `json:"url,omitempty"`
	Ticket  string   `json:"ticket,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

func Ask(ctx context.Context, db *pgxpool.Pool, tenant, issuer string, in Request) (Response, error) {
	var out Response
	if db == nil || issuer == "" {
		return out, errors.New("vault unavailable")
	}
	if in.Operation == "status" && ticketPattern.MatchString(in.Ticket) && in.Alias == "" {
		err := db.QueryRow(ctx, `SELECT status FROM vault_requests WHERE tenant_id=$1 AND ticket=$2 AND expires_at>now()`, tenant, in.Ticket).Scan(&out.Status)
		if err == pgx.ErrNoRows {
			out.Status = "expired"
			return out, nil
		}
		return out, err
	}
	if in.Ticket != "" || !slices.Contains([]string{"add", "list", "open", "github"}, in.Operation) {
		return out, errors.New("invalid vault request")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var names []string
	err = tx.QueryRow(ctx, "SELECT aliases FROM vaults WHERE tenant_id=$1 FOR UPDATE", tenant).Scan(&names)
	if err == pgx.ErrNoRows {
		return out, errors.New("请先在 VitaCore 管理台初始化密匣")
	}
	if err != nil {
		return out, err
	}
	if in.Operation == "open" || in.Operation == "github" {
		if !slices.Contains(names, in.Alias) {
			return out, errors.New("choose an explicitly shared alias")
		}
	} else if in.Alias != "" {
		return out, errors.New("unexpected alias")
	}
	if in.Operation == "list" {
		out.Status = "shared labels only"
		out.Aliases = names
	} else {
		_, err = tx.Exec(ctx, "DELETE FROM vault_requests WHERE expires_at<=now()")
		if err != nil {
			return out, err
		}
		out.Status = "pending"
		out.Ticket = strings.ToLower(rand.Text())
		tag, err := tx.Exec(ctx, `INSERT INTO vault_requests(tenant_id,ticket,purpose,alias)
 SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM vault_requests WHERE tenant_id=$1)<100`, tenant, out.Ticket, in.Operation, in.Alias)
		if err != nil || tag.RowsAffected() != 1 {
			return Response{}, errors.New("request limit reached")
		}
		out.URL = issuer + "/vault/#" + out.Ticket
	}
	if err = event(ctx, tx, tenant, "request:"+in.Operation, "MCP", ""); err != nil {
		return Response{}, err
	}
	return out, tx.Commit(ctx)
}
