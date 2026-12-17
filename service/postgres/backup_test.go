package postgres_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/swisscom/backman/config"
	"github.com/swisscom/backman/log"
	"github.com/swisscom/backman/service"
	"github.com/swisscom/backman/state"
)

func TestLocalBackupUploadFailure(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("location"):
			io.WriteString(w, "<LocationConstraint>us-east-1</LocationConstraint>")
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case (r.Method == http.MethodPut || r.Method == http.MethodPost) && strings.HasPrefix(r.URL.Path, "/backups/postgres/db/"):
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>upload rejected</Message></Error>")
		default:
			t.Errorf("unexpected storage request after rejected upload: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer store.Close()
	t.Setenv(config.BackmanEnvConfig, "")
	t.Setenv(config.BackmanEnvTeamsWebhook, "")
	cfg := config.Get()
	cfg.S3 = config.S3Config{Host: strings.TrimPrefix(store.URL, "http://"), DisableSSL: true,
		BucketName: "backups", AccessKey: "test-access", SecretKey: "test-secret"}
	log.Init()

	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "pg_dump"), []byte(`#!/bin/sh
while [ "$#" -gt 1 ]; do
	if [ "$1" = "-f" ]; then echo dump > "$2"; exit $?; fi
	shift
done
exit 1
`), 0700); err != nil {
		t.Fatal(err)
	}
	db := config.Service{Name: "db", Binding: config.ServiceBinding{Type: "postgres", Database: "db"},
		LocalBackupPath: dir, Timeout: config.TimeoutDuration{Duration: time.Minute},
		Retention: config.ServiceRetention{Days: 1, Files: 1}}
	localDir := filepath.Join(dir, "postgres", "db")
	if err := os.MkdirAll(localDir, 0700); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(localDir, "previous.gz")
	if err := os.WriteFile(previous, []byte("previous backup"), 0600); err != nil {
		t.Fatal(err)
	}

	err := service.CreateBackup(db)
	assert.ErrorContains(t, err, "upload rejected")
	result, ok := state.Tracker().Get(db)
	assert.True(t, ok)
	assert.Equal(t, "failure", result.Status)
	assert.FileExists(t, previous)
	assert.FileExists(t, filepath.Join(localDir, result.Filename))
}
