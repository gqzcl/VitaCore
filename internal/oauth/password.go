package oauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vitacore/vitacore/internal/config"
	"golang.org/x/crypto/argon2"
)

var ErrCredentials = errors.New("请输入 1–64 个字符的账号和 15–128 个字符的独立密码，不能使用 API 密钥")

func passwordHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func Username(ctx context.Context, db *pgxpool.Pool, c config.Config) (string, error) {
	var name string
	err := db.QueryRow(ctx, "SELECT username FROM oauth_owner WHERE realm=$1", realm(c)).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// ConfigureLogin is only exposed on the human administrator channel.
func ConfigureLogin(ctx context.Context, db *pgxpool.Pool, c config.Config, name, password string) error {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(password)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 || n < 15 || n > 128 || strings.TrimSpace(password) == "" || password == name || password == c.AdminAPIKey || password == c.MemoryAPIKey {
		return ErrCredentials
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	_, err := db.Exec(ctx, `INSERT INTO oauth_owner(realm,username,salt,password_hash) VALUES ($1,$2,$3,$4)
 ON CONFLICT(realm) DO UPDATE SET username=excluded.username,salt=excluded.salt,password_hash=excluded.password_hash`, realm(c), name, salt, passwordHash(password, salt))
	return err
}

func DisableLogin(ctx context.Context, db *pgxpool.Pool, c config.Config) error {
	_, err := db.Exec(ctx, "DELETE FROM oauth_owner WHERE realm=$1", realm(c))
	return err
}

// Bound memory independently of the request rate. Do not hold a DB connection while hashing.
var passwordSlots = make(chan struct{}, 2)
var errBusy = errors.New("password verification busy")

func (s *server) verifyPassword(ctx context.Context, name, password string) ([]byte, error) {
	if !s.passwordAttempts.Allow() {
		return nil, errBusy
	}
	select {
	case passwordSlots <- struct{}{}:
		defer func() { <-passwordSlots }()
	default:
		return nil, errBusy
	}
	var username string
	var salt, hash []byte
	err := s.db.QueryRow(ctx, "SELECT username,salt,password_hash FROM oauth_owner WHERE realm=$1", s.realm).Scan(&username, &salt, &hash)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(passwordHash(password, salt), hash) != 1 || strings.TrimSpace(name) != username {
		return nil, pgx.ErrNoRows
	}
	return salt, nil
}
