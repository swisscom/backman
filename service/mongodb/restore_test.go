package mongodb

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swisscom/backman/config"
	"github.com/swisscom/backman/log"
)

type testArchive struct {
	key string
}

func (a *testArchive) DownloadWithContext(_ context.Context, key string) (io.ReadCloser, error) {
	a.key = key
	return io.NopCloser(strings.NewReader("source archive")), nil
}

func TestRestoreUsesTargetConnectionAndSourceArchive(t *testing.T) {
	log.Init()
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("CAPTURE", filepath.Join(dir, "restore"))
	if err := os.WriteFile(filepath.Join(dir, "mongorestore"), []byte(`#!/bin/sh
set -e
printf '%s\n' "$@" > "$CAPTURE.args"
cat > "$CAPTURE.stdin"
`), 0700); err != nil {
		t.Fatal(err)
	}

	source := config.Service{Name: "source", Binding: config.ServiceBinding{
		URI: "mongodb://source", SSL: config.SSLConfiguration{CACertPath: "source-ca"},
	}, RestoreOptions: []string{"--drop"}}
	target := config.Service{Name: "target", Binding: config.ServiceBinding{
		URI: "mongodb://target", SSL: config.SSLConfiguration{
			CACertPath: "target-ca", PEMKeyPath: "target-pem", PEMKeyPassword: "target password",
		},
	}}
	archive := &testArchive{}
	key := "mongodb/source/backup.gz"
	if err := Restore(t.Context(), archive, source, target, key); err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, key, archive.key)
	data, err := os.ReadFile(filepath.Join(dir, "restore.stdin"))
	assert.NoError(t, err)
	assert.Equal(t, "source archive", string(data))
	args, err := os.ReadFile(filepath.Join(dir, "restore.args"))
	assert.NoError(t, err)
	assert.Equal(t, []string{"--uri", target.Binding.URI, "--gzip", "--archive", "--drop", "--ssl",
		"--sslPEMKeyFile=target-pem", "--sslPEMKeyPassword=target password", "--sslCAFile=target-ca"},
		strings.Split(strings.TrimSuffix(string(args), "\n"), "\n"))
}
