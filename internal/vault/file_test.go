package vault

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileRejects(t *testing.T) {
	t.Parallel()

	salt := []byte("0123456789abcdef")
	tests := map[string]struct {
		file File
		want string
	}{
		"соль 15 байт":            {File{FileName: "a.pdf", Salt: salt[:15]}, "соль файла 15 байт"},
		"без соли":                {File{FileName: "a.pdf"}, "соль файла 0 байт"},
		"отрицательный размер":    {File{FileName: "a.pdf", Size: -1, Salt: salt}, "размер файла отрицательный"},
		"имя с каталогом":         {File{FileName: "docs/a.pdf", Salt: salt}, "без каталогов"},
		"имя с каталогом Windows": {File{FileName: `C:\a.pdf`, Salt: salt}, "без каталогов"},
		"пустое имя":              {File{Salt: salt}, "без каталогов"},
		"имя из двух точек":       {File{FileName: "..", Salt: salt}, "без каталогов"},
	}
	for name, tt := range tests {
		_, err := Marshal(Record{Type: TypeFile, Name: "отчёт", File: &tt.file})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tt.want, name)
	}
}

func TestFileRecordShape(t *testing.T) {
	t.Parallel()

	_, err := Marshal(Record{Type: TypeFile, Name: "отчёт", Text: &Text{Text: "x"}})
	require.ErrorContains(t, err, "ровно один блок данных file")

	data, err := Marshal(sampleRecords()[TypeFile])
	require.NoError(t, err)
	assert.Contains(t, string(data), `"salt":"MDEyMzQ1Njc4OWFiY2RlZg=="`)
	_, err = Unmarshal(data, TypeLogin)
	require.ErrorIs(t, err, ErrTypeMismatch)
}
