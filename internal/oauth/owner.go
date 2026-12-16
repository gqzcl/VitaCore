package oauth

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
)

// IssuePIN is intentionally available only via the local owner CLI.
func IssuePIN(ctx context.Context, db *pgxpool.Pool, c config.Config) (string, error) {
	pin := rand.Text()
	_, err := db.Exec(ctx, `INSERT INTO oauth_pins(realm,pin_hash) VALUES ($1,$2)`, realm(c), digest(pin))
	if err != nil {
		return "", err
	}
	return pin, nil
}

type Client struct {
	ID        string
	Redirects []string
	Expires   time.Time
}

func Active(ctx context.Context, db *pgxpool.Pool, c config.Config) ([]Client, error) {
	rows, e := db.Query(ctx, `SELECT c.client_id,c.redirects,max(g.expires_at) FROM oauth_clients c JOIN oauth_grants g USING(client_id) WHERE c.realm=$1 AND g.expires_at>now() GROUP BY c.id`, realm(c))
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Client])
}
func Revoke(ctx context.Context, db *pgxpool.Pool, c config.Config, id string) (bool, error) {
	tag, e := db.Exec(ctx, `DELETE FROM oauth_clients WHERE realm=$1 AND client_id=$2`, realm(c), id)
	return tag.RowsAffected() > 0, e
}
