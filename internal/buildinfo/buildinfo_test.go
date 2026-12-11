package buildinfo

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPrint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		version string
		date    string
		commit  string
		want    string
	}{
		{
			name: "пустые значения",
			want: "Build version: N/A\nBuild date: N/A\nBuild commit: N/A\n",
		},
		{
			name:    "значения по умолчанию",
			version: "N/A",
			date:    "N/A",
			commit:  "N/A",
			want:    "Build version: N/A\nBuild date: N/A\nBuild commit: N/A\n",
		},
		{
			name:    "все значения заданы",
			version: "v0.1.0",
			date:    "2026-12-14T09:00:00Z",
			commit:  "1a2b3c4",
			want:    "Build version: v0.1.0\nBuild date: 2026-12-14T09:00:00Z\nBuild commit: 1a2b3c4\n",
		},
		{
			name:    "задана только версия",
			version: "v0.1.0",
			want:    "Build version: v0.1.0\nBuild date: N/A\nBuild commit: N/A\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			Print(&out, tt.version, tt.date, tt.commit)

			assert.Equal(t, tt.want, out.String())
		})
	}
}
