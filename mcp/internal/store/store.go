// Package store persists sign-ins in SQLite. YNAB tokens are encrypted, and
// every secret handed out by this server is stored only as a hash.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // database driver
)

const (
	CodeLifetime    = 5 * time.Minute
	AccessLifetime  = time.Hour
	RefreshLifetime = 90 * 24 * time.Hour
	FlowLifetime    = 10 * time.Minute

	// A client that loses the response to a refresh retries with the same
	// token. Within this window that is a retry, after it that is a replay.
	refreshRetryWindow = time.Minute

	unusedClientLifetime = 30 * 24 * time.Hour
	maxUnusedClients     = 10_000
)

var (
	ErrNotFound       = errors.New("not found")
	ErrTooManyClients = errors.New("too many registered clients")
)

const schema = `
CREATE TABLE IF NOT EXISTS clients (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	redirect_uris TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS flows (
	id_hash TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	browser_hash TEXT NOT NULL,
	data BLOB NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS grants (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	client_id TEXT NOT NULL,
	browser_hash TEXT NOT NULL,
	can_write INTEGER NOT NULL,
	ynab_tokens BLOB NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS grants_user ON grants (user_id);
CREATE INDEX IF NOT EXISTS grants_client ON grants (client_id);
CREATE INDEX IF NOT EXISTS grants_browser ON grants (browser_hash);
CREATE TABLE IF NOT EXISTS codes (
	code_hash TEXT PRIMARY KEY,
	grant_id TEXT NOT NULL REFERENCES grants (id) ON DELETE CASCADE,
	redirect_uri TEXT NOT NULL,
	challenge TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	used INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS codes_grant ON codes (grant_id);
CREATE TABLE IF NOT EXISTS tokens (
	token_hash TEXT PRIMARY KEY,
	grant_id TEXT NOT NULL REFERENCES grants (id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at INTEGER
);
CREATE INDEX IF NOT EXISTS tokens_grant ON tokens (grant_id);
`

type Store struct {
	db   *sql.DB
	aead cipher.AEAD
	// Now is replaced in tests.
	Now func() time.Time
}

type Client struct {
	ID           string
	Name         string
	RedirectURIs []string
}

type YNABTokens struct {
	Access    string    `json:"access"`
	Refresh   string    `json:"refresh"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Grant struct {
	ID       string
	UserID   string
	ClientID string
	CanWrite bool
	YNAB     YNABTokens
}

type Code struct {
	ClientID    string
	RedirectURI string
	Challenge   string
}

// Issued is a fresh pair of tokens for an MCP client.
type Issued struct {
	Access   string
	Refresh  string
	CanWrite bool
}

// Open opens the database, creating it when needed. The key must be 32 bytes.
func Open(path string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path}).String() +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)&_txlock=immediate"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// SQLite has a single writer. One connection avoids lock contention.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()

		return nil, fmt.Errorf("prepare database: %w", err)
	}

	return &Store{db: db, aead: aead, Now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error {
	var one int

	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// RandomToken returns 256 bits of randomness, safe for use in URLs.
func RandomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails, see crypto/rand

	return base64.RawURLEncoding.EncodeToString(raw)
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// seal encrypts value. The label ties the ciphertext to the row it belongs to.
func (s *Store) seal(label string, value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)

	return s.aead.Seal(nonce, nonce, plain, []byte(label)), nil
}

func (s *Store) unseal(label string, sealed []byte, target any) error {
	size := s.aead.NonceSize()
	if len(sealed) < size {
		return errors.New("stored value is too short")
	}

	plain, err := s.aead.Open(nil, sealed[:size], sealed[size:], []byte(label))
	if err != nil {
		return errors.New("cannot decrypt stored value, was ENCRYPTION_KEY changed?")
	}

	return json.Unmarshal(plain, target)
}

func (s *Store) inTx(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	if err := work(tx); err != nil {
		_ = tx.Rollback()

		return err
	}

	return tx.Commit()
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}

	return err
}

func (s *Store) SaveClient(ctx context.Context, client Client) error {
	uris, err := json.Marshal(client.RedirectURIs)
	if err != nil {
		return err
	}

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO clients (id, name, redirect_uris, created_at)
		SELECT ?, ?, ?, ? WHERE (
			SELECT COUNT(*) FROM clients WHERE id NOT IN (SELECT client_id FROM grants)
		) < ?`,
		client.ID, client.Name, string(uris), s.Now().Unix(), maxUnusedClients)
	if err != nil {
		return err
	}

	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return ErrTooManyClients
	}

	return nil
}

func (s *Store) Client(ctx context.Context, id string) (Client, error) {
	client := Client{ID: id}
	uris := ""

	if err := s.db.QueryRowContext(ctx,
		`SELECT name, redirect_uris FROM clients WHERE id = ?`, id,
	).Scan(&client.Name, &uris); err != nil {
		return Client{}, notFound(err)
	}

	return client, json.Unmarshal([]byte(uris), &client.RedirectURIs)
}

// SaveFlow stores one step of a sign-in and returns its single-use ID. Only the
// browser that started the flow can continue it.
func (s *Store) SaveFlow(ctx context.Context, kind, browser string, data any) (string, error) {
	id := RandomToken()

	sealed, err := s.seal("flow:"+hash(id), data)
	if err != nil {
		return "", err
	}

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO flows (id_hash, kind, browser_hash, data, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hash(id), kind, hash(browser), sealed, s.Now().Add(FlowLifetime).Unix())

	return id, err
}

// TakeFlow loads and deletes a step of a sign-in.
func (s *Store) TakeFlow(ctx context.Context, kind, browser, id string, target any) error {
	var sealed []byte

	if err := s.db.QueryRowContext(ctx,
		`DELETE FROM flows WHERE id_hash = ? AND kind = ? AND browser_hash = ? AND expires_at > ? RETURNING data`,
		hash(id), kind, hash(browser), s.Now().Unix(),
	).Scan(&sealed); err != nil {
		return notFound(err)
	}

	return s.unseal("flow:"+hash(id), sealed, target)
}

// CreateGrant stores a completed sign-in and returns the authorization code
// the client exchanges for tokens.
func (s *Store) CreateGrant(ctx context.Context, grant Grant, browser string, code Code) (string, error) {
	grant.ID = RandomToken()
	secret := RandomToken()

	sealed, err := s.seal("grant:"+grant.ID, grant.YNAB)
	if err != nil {
		return "", err
	}

	return secret, s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO grants (id, user_id, client_id, browser_hash, can_write, ynab_tokens, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			grant.ID, grant.UserID, code.ClientID, hash(browser), grant.CanWrite, sealed, s.Now().Unix(),
		); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx,
			`INSERT INTO codes (code_hash, grant_id, redirect_uri, challenge, expires_at) VALUES (?, ?, ?, ?, ?)`,
			hash(secret), grant.ID, code.RedirectURI, code.Challenge, s.Now().Add(CodeLifetime).Unix())

		return err
	})
}

// ExchangeCode swaps an authorization code for tokens if check accepts it.
// Using a code twice revokes everything issued from it.
func (s *Store) ExchangeCode(ctx context.Context, secret string, check func(Code) bool) (Issued, error) {
	issued := Issued{}
	valid := false

	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var (
			code      Code
			grantID   string
			expiresAt int64
			used      bool
		)

		if err := tx.QueryRowContext(ctx,
			`SELECT c.grant_id, c.redirect_uri, c.challenge, c.expires_at, c.used, g.client_id, g.can_write
			FROM codes c JOIN grants g ON g.id = c.grant_id WHERE c.code_hash = ?`, hash(secret),
		).Scan(
			&grantID, &code.RedirectURI, &code.Challenge, &expiresAt, &used, &code.ClientID, &issued.CanWrite,
		); err != nil {
			return notFound(err)
		}

		if !check(code) {
			return nil
		}

		if used {
			_, err := tx.ExecContext(ctx, `DELETE FROM grants WHERE id = ?`, grantID)

			return err
		}

		if expiresAt <= s.Now().Unix() {
			return nil
		}

		if _, err := tx.ExecContext(ctx, `UPDATE codes SET used = 1 WHERE code_hash = ?`, hash(secret)); err != nil {
			return err
		}

		valid = true

		return s.issue(ctx, tx, grantID, &issued)
	})
	if err == nil && !valid {
		err = ErrNotFound
	}

	return issued, err
}

// Refresh rotates a refresh token. Replaying an old one revokes the grant.
func (s *Store) Refresh(ctx context.Context, secret, clientID string) (Issued, error) {
	issued := Issued{}
	valid := false
	now := s.Now()

	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var (
			grantID string
			usedAt  sql.NullInt64
		)

		if err := tx.QueryRowContext(ctx,
			`SELECT t.grant_id, t.used_at, g.can_write FROM tokens t JOIN grants g ON g.id = t.grant_id
			WHERE t.token_hash = ? AND t.kind = 'refresh' AND t.expires_at > ? AND g.client_id = ?`,
			hash(secret), now.Unix(), clientID,
		).Scan(&grantID, &usedAt, &issued.CanWrite); err != nil {
			return notFound(err)
		}

		if usedAt.Valid && now.Sub(time.Unix(usedAt.Int64, 0)) > refreshRetryWindow {
			_, err := tx.ExecContext(ctx, `DELETE FROM grants WHERE id = ?`, grantID)

			return err
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE tokens SET used_at = COALESCE(used_at, ?) WHERE token_hash = ?`, now.Unix(), hash(secret),
		); err != nil {
			return err
		}

		valid = true

		return s.issue(ctx, tx, grantID, &issued)
	})
	if err == nil && !valid {
		err = ErrNotFound
	}

	return issued, err
}

func (s *Store) issue(ctx context.Context, tx *sql.Tx, grantID string, issued *Issued) error {
	issued.Access = RandomToken()
	issued.Refresh = RandomToken()

	_, err := tx.ExecContext(ctx,
		`INSERT INTO tokens (token_hash, grant_id, kind, expires_at) VALUES (?, ?, 'access', ?), (?, ?, 'refresh', ?)`,
		hash(issued.Access), grantID, s.Now().Add(AccessLifetime).Unix(),
		hash(issued.Refresh), grantID, s.Now().Add(RefreshLifetime).Unix())

	return err
}

// GrantByAccessToken returns the grant and the expiry of the access token.
func (s *Store) GrantByAccessToken(ctx context.Context, secret string) (Grant, time.Time, error) {
	var (
		grantID   string
		expiresAt int64
	)

	if err := s.db.QueryRowContext(ctx,
		`SELECT grant_id, expires_at FROM tokens WHERE token_hash = ? AND kind = 'access' AND expires_at > ?`,
		hash(secret), s.Now().Unix(),
	).Scan(&grantID, &expiresAt); err != nil {
		return Grant{}, time.Time{}, notFound(err)
	}

	grant, err := s.Grant(ctx, grantID)

	return grant, time.Unix(expiresAt, 0), err
}

func (s *Store) Grant(ctx context.Context, id string) (Grant, error) {
	grant := Grant{ID: id}

	var sealed []byte

	if err := s.db.QueryRowContext(ctx,
		`SELECT user_id, client_id, can_write, ynab_tokens FROM grants WHERE id = ?`, id,
	).Scan(&grant.UserID, &grant.ClientID, &grant.CanWrite, &sealed); err != nil {
		return Grant{}, notFound(err)
	}

	return grant, s.unseal("grant:"+id, sealed, &grant.YNAB)
}

func (s *Store) UpdateYNABTokens(ctx context.Context, grantID string, tokens YNABTokens) error {
	sealed, err := s.seal("grant:"+grantID, tokens)
	if err != nil {
		return err
	}

	_, err = s.db.ExecContext(ctx, `UPDATE grants SET ynab_tokens = ? WHERE id = ?`, sealed, grantID)

	return err
}

func (s *Store) DeleteGrant(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE id = ?`, id)

	return err
}

// RevokeToken deletes the grant that an access or refresh token belongs to.
func (s *Store) RevokeToken(ctx context.Context, secret, clientID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM grants WHERE client_id = ? AND id = (SELECT grant_id FROM tokens WHERE token_hash = ?)`,
		clientID, hash(secret))

	return err
}

func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE user_id = ?`, userID)

	return err
}

// CountForBrowser counts the sign-ins of every user who used this browser.
func (s *Store) CountForBrowser(ctx context.Context, browser string) (int, error) {
	count := 0
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM grants WHERE user_id IN (SELECT user_id FROM grants WHERE browser_hash = ?)`,
		hash(browser)).Scan(&count)

	return count, err
}

func (s *Store) DeleteForBrowser(ctx context.Context, browser string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM grants WHERE user_id IN (SELECT user_id FROM grants WHERE browser_hash = ?)`,
		hash(browser))

	return err
}

// Purge removes everything that has expired.
func (s *Store) Purge(ctx context.Context) error {
	now := s.Now()

	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, step := range []struct {
			query string
			arg   int64
		}{
			{`DELETE FROM flows WHERE expires_at <= ?`, now.Unix()},
			{`DELETE FROM tokens WHERE expires_at <= ?`, now.Unix()},
			// A grant is alive while it has a usable refresh token or a code
			// that can still be exchanged.
			{`DELETE FROM grants WHERE id NOT IN (SELECT grant_id FROM tokens WHERE kind = 'refresh')
				AND id NOT IN (SELECT grant_id FROM codes WHERE expires_at > ?)`, now.Unix()},
			{`DELETE FROM clients WHERE created_at <= ? AND id NOT IN (SELECT client_id FROM grants)`,
				now.Add(-unusedClientLifetime).Unix()},
		} {
			if _, err := tx.ExecContext(ctx, step.query, step.arg); err != nil {
				return err
			}
		}

		return nil
	})
}
