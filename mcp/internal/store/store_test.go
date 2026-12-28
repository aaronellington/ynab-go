package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T, path string, key byte) *Store {
	t.Helper()

	s, err := Open(path, bytes.Repeat([]byte{key}, 32))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	return s
}

func signIn(t *testing.T, s *Store) (string, Issued) {
	t.Helper()

	code, err := s.CreateGrant(context.Background(), Grant{
		UserID: "user", YNAB: YNABTokens{Access: "ynab-access-secret", Refresh: "ynab-refresh-secret"},
	}, "browser-secret", Code{ClientID: "client"})
	if err != nil {
		t.Fatal(err)
	}

	issued, err := s.ExchangeCode(context.Background(), code, func(Code) bool { return true })
	if err != nil {
		t.Fatal(err)
	}

	return code, issued
}

func TestNoSecretIsStoredInPlainText(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "test.db")
	s := open(t, path, 1)
	code, issued := signIn(t, s)

	files, err := filepath.Glob(filepath.Join(directory, "*"))
	if err != nil || len(files) == 0 {
		t.Fatal("no database files", err)
	}

	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		for _, secret := range []string{
			"ynab-access-secret", "ynab-refresh-secret", "browser-secret", code, issued.Access, issued.Refresh,
		} {
			if bytes.Contains(content, []byte(secret)) {
				t.Errorf("%s contains %s", file, secret)
			}
		}
	}

	if _, _, err := open(t, path, 2).GrantByAccessToken(context.Background(), issued.Access); err == nil {
		t.Fatal("a wrong key was accepted")
	}

	grant, _, err := open(t, path, 1).GrantByAccessToken(context.Background(), issued.Access)
	if err != nil || grant.YNAB.Access != "ynab-access-secret" {
		t.Fatalf("%+v %v", grant, err)
	}
}

func TestExpiryAndPurge(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "test.db"), 1)
	_, issued := signIn(t, s)

	if err := s.SaveClient(ctx, Client{ID: "unused"}); err != nil {
		t.Fatal(err)
	}

	advance := func(by time.Duration) {
		s.Now = func() time.Time { return time.Now().Add(by) }

		if err := s.Purge(ctx); err != nil {
			t.Fatal(err)
		}
	}

	advance(AccessLifetime + time.Minute)

	if _, _, err := s.GrantByAccessToken(ctx, issued.Access); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired token was accepted: %v", err)
	}

	issued, err := s.Refresh(ctx, issued.Refresh, "client")
	if err != nil {
		t.Fatal(err)
	}

	advance(unusedClientLifetime + time.Minute)

	if _, err := s.Client(ctx, "unused"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the unused client was kept: %v", err)
	}

	advance(RefreshLifetime + 2*AccessLifetime)

	if _, err := s.Refresh(ctx, issued.Refresh, "client"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired refresh token was accepted: %v", err)
	}

	count := 0
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM grants`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("%d grants were kept, %v", count, err)
	}
}
