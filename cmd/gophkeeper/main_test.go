package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const buildinfoPkg = "github.com/mgfan1/gophkeeper/internal/buildinfo"

func TestBuiltClientVersion(t *testing.T) {
	t.Parallel()

	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go не найден в PATH")
	}

	tests := []struct {
		name    string
		ldflags string
		want    []string
	}{
		{
			name: "сборка с параметрами",
			ldflags: "-X " + buildinfoPkg + ".Version=v0.1.0" +
				" -X " + buildinfoPkg + ".Date=2026-12-14T09:00:00Z" +
				" -X " + buildinfoPkg + ".Commit=1a2b3c4",
			want: []string{"Build version: v0.1.0", "Build date: 2026-12-14T09:00:00Z", "Build commit: 1a2b3c4"},
		},
		{
			name:    "пустое значение",
			ldflags: "-X " + buildinfoPkg + ".Commit=",
			want:    []string{"Build commit: N/A"},
		},
		{
			name: "сборка без параметров",
			want: []string{"Build version: N/A", "Build date: N/A", "Build commit: N/A"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			bin := filepath.Join(t.TempDir(), "gophkeeper")
			if runtime.GOOS == "windows" {
				bin += ".exe"
			}
			args := []string{"build", "-o", bin}
			if tt.ldflags != "" {
				args = append(args, "-ldflags", tt.ldflags)
			}
			out, err := exec.CommandContext(t.Context(), gobin, append(args, ".")...).CombinedOutput()
			require.NoError(t, err, string(out))

			var stdout, stderr bytes.Buffer
			version := exec.CommandContext(t.Context(), bin, "version")
			version.Stdout = &stdout
			version.Stderr = &stderr
			require.NoError(t, version.Run())

			for _, line := range tt.want {
				assert.Contains(t, stdout.String(), line)
			}
			assert.Empty(t, stderr.String())
		})
	}
}
