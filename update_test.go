package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestShortSHAAndCurrentCommit(t *testing.T) {
	if got := shortSHA("1234567890abcdef\n"); got != "1234567" {
		t.Fatalf("shortSHA = %q, want 1234567", got)
	}
	if got := shortSHA("abc"); got != "abc" {
		t.Fatalf("shortSHA short = %q, want abc", got)
	}

	orig := buildCommit
	defer func() { buildCommit = orig }()

	buildCommit = "abcdef1234567"
	if got := currentCommit(); got != "abcdef1" {
		t.Fatalf("currentCommit = %q, want abcdef1", got)
	}
}

func TestFetchLatestCommit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github.sha" {
			t.Fatalf("unexpected Accept header: %q", r.Header.Get("Accept"))
		}
		_, _ = w.Write([]byte("9876543210fedcba9876543210fedcba98765432\n"))
	}))
	defer srv.Close()

	sha, err := fetchLatestCommit(context.Background(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatalf("fetchLatestCommit error: %v", err)
	}
	if sha != "9876543" {
		t.Fatalf("sha = %q, want 9876543", sha)
	}
}

func TestFetchLatestCommitErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()

	_, err := fetchLatestCommit(context.Background(), srv.Client(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got %v", err)
	}
}
