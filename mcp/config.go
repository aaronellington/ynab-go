package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type config struct {
	Listen         string
	PublicURL      string
	ClientID       string
	ClientSecret   string
	EncryptionKey  []byte
	DatabasePath   string
	AllowedUserIDs []string
	Contact        string
}

func loadConfig(getenv func(string) string) (config, error) {
	optional := func(name, fallback string) string {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			return value
		}

		return fallback
	}

	result := config{
		Listen:       optional("LISTEN_ADDRESS", ":8080"),
		ClientID:     optional("YNAB_CLIENT_ID", ""),
		ClientSecret: optional("YNAB_CLIENT_SECRET", ""),
		DatabasePath: optional("DATABASE_PATH", "/data/mcp-for-ynab.db"),
		Contact:      optional("OPERATOR_CONTACT", ""),
	}

	var (
		problems []error
		err      error
	)

	if result.ClientID == "" || result.ClientSecret == "" {
		problems = append(problems, errors.New("YNAB_CLIENT_ID and YNAB_CLIENT_SECRET are required"))
	}

	if result.PublicURL, err = parsePublicURL(optional("PUBLIC_URL", "")); err != nil {
		problems = append(problems, err)
	}

	result.EncryptionKey, err = base64.StdEncoding.DecodeString(optional("ENCRYPTION_KEY", ""))
	if err != nil || len(result.EncryptionKey) != 32 {
		problems = append(problems, errors.New("ENCRYPTION_KEY must be 32 bytes in base64, create one with: openssl rand -base64 32"))
	}

	for id := range strings.SplitSeq(optional("ALLOWED_YNAB_USER_IDS", ""), ",") {
		if id = strings.TrimSpace(id); id != "" {
			result.AllowedUserIDs = append(result.AllowedUserIDs, id)
		}
	}

	return result, errors.Join(problems...)
}

func parsePublicURL(value string) (string, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		strings.Trim(parsed.Path, "/") != "" {
		return "", errors.New("PUBLIC_URL must be the address of this server without a path, like https://budget.example.com")
	}

	host := parsed.Hostname()
	if parsed.Scheme != "https" &&
		(parsed.Scheme != "http" || (host != "localhost" && host != "127.0.0.1")) {
		return "", fmt.Errorf("PUBLIC_URL must use https, http only works for localhost")
	}

	return parsed.Scheme + "://" + strings.ToLower(parsed.Host), nil
}
