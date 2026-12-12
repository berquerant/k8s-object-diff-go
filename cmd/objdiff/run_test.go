package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunExitCodes(t *testing.T) {
	const (
		manifestA = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: a
`
		manifestB = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: b
`
	)

	dir := t.TempDir()
	fileA := filepath.Join(dir, "a.yml")
	fileB := filepath.Join(dir, "b.yml")
	require.NoError(t, os.WriteFile(fileA, []byte(manifestA), 0o600))
	require.NoError(t, os.WriteFile(fileB, []byte(manifestB), 0o600))

	for _, tc := range []struct {
		name         string
		args         []string
		stdin        string
		wantCode     int
		wantOutMatch string
	}{
		{
			name:     "identical files exit 0",
			args:     []string{fileA, fileA},
			wantCode: 0,
		},
		{
			name:         "differing files exit 1",
			args:         []string{fileA, fileB},
			wantCode:     1,
			wantOutMatch: "-  key: a",
		},
		{
			name:         "differing files with --success exit 0",
			args:         []string{"--success", fileA, fileB},
			wantCode:     0,
			wantOutMatch: "+  key: b",
		},
		{
			name:         "stdin differs exit 1",
			args:         []string{"-", fileB},
			stdin:        manifestA,
			wantCode:     1,
			wantOutMatch: "-  key: a",
		},
		{
			name:     "stdin identical exit 0",
			args:     []string{fileA, "-"},
			stdin:    manifestA,
			wantCode: 0,
		},
		{
			name:         "version flag exits 0",
			args:         []string{"--version"},
			wantCode:     0,
			wantOutMatch: "Version:",
		},
		{
			name:         "help flag exits 0",
			args:         []string{"--help"},
			wantCode:     0,
			wantOutMatch: "## Usage",
		},
		{
			name:     "missing arguments exits 2",
			args:     []string{fileA},
			wantCode: exitCodeFailure,
		},
		{
			name:     "unknown flag exits 2",
			args:     []string{"--no-such-flag", fileA, fileB},
			wantCode: exitCodeFailure,
		},
		{
			name:     "invalid out mode exits 2",
			args:     []string{"-o", "invalid", fileA, fileB},
			wantCode: exitCodeFailure,
		},
		{
			name:     "empty out mode exits 2",
			args:     []string{"-o", "", fileA, fileB},
			wantCode: exitCodeFailure,
		},
		{
			name:     "nonexistent file exits 2",
			args:     []string{filepath.Join(dir, "missing.yml"), fileB},
			wantCode: exitCodeFailure,
		},
		{
			name:     "debug and quiet flags parse cleanly",
			args:     []string{"--debug", "--quiet", fileA, fileA},
			wantCode: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, strings.NewReader(tc.stdin), &stdout, &stderr)
			assert.Equal(t, tc.wantCode, code)
			if tc.wantOutMatch != "" {
				assert.Contains(t, stdout.String(), tc.wantOutMatch)
			}
		})
	}
}
