package ynab

import (
	"net/http"
	"time"
)

type ConfigFunc func(s *Service)

func SetRoundTripper(rt http.RoundTripper) ConfigFunc {
	return func(s *Service) {
		s.client.httpClient.Transport = rt
	}
}

// SetTimeout overrides the default timeout of 5 seconds. Full budget exports
// can take longer than that.
func SetTimeout(timeout time.Duration) ConfigFunc {
	return func(s *Service) {
		s.client.httpClient.Timeout = timeout
	}
}
