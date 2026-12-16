package oauth

import (
	"crypto/subtle"
	"net/http"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var verifierPattern = regexp.MustCompile(`^[a-zA-Z0-9._~-]{43,128}$`)

func (s *server) exchange(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := r.PostForm
	id, secret := p.Get("client_id"), p.Get("client_secret")
	method := "none"
	if len(r.Header.Values("Authorization")) > 0 {
		name, password, ok := r.BasicAuth()
		if !ok || len(r.Header.Values("Authorization")) != 1 || p.Has("client_secret") || (id != "" && name != id) {
			fail(w, "invalid_client")
			return
		}
		id, secret, method = name, password, "client_secret_basic"
	} else if p.Has("client_secret") {
		method = "client_secret_post"
	}
	var want string
	err := s.db.QueryRow(ctx, `SELECT secret_hash FROM oauth_clients WHERE realm=$1 AND client_id=$2 AND auth_method=$3`, s.realm, id, method).Scan(&want)
	if err != nil && err != pgx.ErrNoRows {
		unavailable(w)
		return
	}
	if err != nil || method != "none" && subtle.ConstantTimeCompare([]byte(want), []byte(digest(secret))) != 1 {
		if method == "client_secret_basic" {
			w.Header().Set("WWW-Authenticate", `Basic realm="VitaCore"`)
			reply(w, 401, object{"error": "invalid_client"})
		} else {
			fail(w, "invalid_client")
		}
		return
	}
	if r.URL.Path == "/oauth/revoke" {
		if p.Get("token") == "" {
			fail(w, "invalid_request")
			return
		}
		_, err = s.db.Exec(ctx, `DELETE FROM oauth_grants WHERE client_id=$1 AND (access_hash=$2 OR refresh_hash=$2 OR id IN (SELECT grant_id FROM oauth_spent_refresh WHERE token_hash=$2))`, id, digest(p.Get("token")))
		if err != nil {
			unavailable(w)
			return
		}
		w.WriteHeader(200)
		return
	}
	if !s.validTarget(p) {
		fail(w, "invalid_target")
		return
	}
	access, refresh := "vc_at_"+random(), "vc_rt_"+random()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		unavailable(w)
		return
	}
	defer tx.Rollback(ctx)
	var grant uuid.UUID
	switch p.Get("grant_type") {
	case "authorization_code":
		verifier := p.Get("code_verifier")
		if !verifierPattern.MatchString(verifier) || !s.redirectOK(p.Get("redirect_uri")) {
			fail(w, "invalid_grant")
			return
		}
		err = tx.QueryRow(ctx, `UPDATE oauth_grants SET code_hash=NULL,expires_at=now()+interval '30 days'
 WHERE client_id=$1 AND code_hash=$2 AND redirect_uri=$3 AND challenge=$4 AND expires_at>now() RETURNING id`,
			id, digest(p.Get("code")), p.Get("redirect_uri"), digest(verifier)).Scan(&grant)
	case "refresh_token":
		old := digest(p.Get("refresh_token"))
		err = tx.QueryRow(ctx, `SELECT id FROM oauth_grants WHERE client_id=$1 AND refresh_hash=$2 AND expires_at>now() FOR UPDATE`, id, old).Scan(&grant)
		if err == pgx.ErrNoRows {
			// A concurrent rotation may have committed while we waited for its lock.
			// Use a fresh READ COMMITTED snapshot to detect reuse and revoke its family.
			_, err = tx.Exec(ctx, `DELETE FROM oauth_grants WHERE client_id=$1 AND id IN (SELECT grant_id FROM oauth_spent_refresh WHERE token_hash=$2)`, id, old)
			if err != nil || tx.Commit(ctx) != nil {
				unavailable(w)
				return
			}
			fail(w, "invalid_grant")
			return
		}
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO oauth_spent_refresh(grant_id,token_hash) VALUES ($1,$2)`, grant, old)
		}
	default:
		fail(w, "unsupported_grant_type")
		return
	}
	if err == pgx.ErrNoRows {
		fail(w, "invalid_grant")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	var ttl int
	err = tx.QueryRow(ctx, `UPDATE oauth_grants SET access_hash=$2,refresh_hash=$3,access_until=least(now()+interval '15 minutes',expires_at)
 WHERE id=$1 RETURNING floor(extract(epoch FROM access_until-now()))::integer`, grant, digest(access), digest(refresh)).Scan(&ttl)
	if err != nil || tx.Commit(ctx) != nil {
		unavailable(w)
		return
	}
	reply(w, 200, object{"access_token": access, "token_type": "Bearer", "expires_in": ttl, "refresh_token": refresh, "scope": "mcp"})
}
