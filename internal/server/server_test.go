package server

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunPrintsBuildInfo(t *testing.T) {
	t.Parallel()

	var stderr bytes.Buffer
	err := Run(t.Context(), nil, func(string) string { return "" }, &stderr)

	require.NoError(t, err)
	assert.Contains(t, stderr.String(), "Build version: ")
}
