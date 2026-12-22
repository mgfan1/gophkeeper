package migrations

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var migrationName = regexp.MustCompile(`^(\d+)_\w+\.(up|down)\.sql$`)

func checkPairs(fsys fs.FS) error {
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	type pair struct{ up, down string }
	pairs := map[string]*pair{}
	var errs []error
	for _, name := range files {
		m := migrationName.FindStringSubmatch(name)
		if m == nil {
			errs = append(errs, fmt.Errorf("%s: имя не по шаблону NNNNNN_имя.up.sql", name))
			continue
		}
		p := pairs[m[1]]
		if p == nil {
			p = &pair{}
			pairs[m[1]] = p
		}
		slot := &p.up
		if m[2] == "down" {
			slot = &p.down
		}
		if *slot != "" {
			errs = append(errs, fmt.Errorf("%s: номер %s уже занят файлом %s", name, m[1], *slot))
			continue
		}
		*slot = name
	}
	for _, p := range pairs {
		switch {
		case p.down == "":
			errs = append(errs, fmt.Errorf("%s: нет парной миграции down", p.up))
		case p.up == "":
			errs = append(errs, fmt.Errorf("%s: нет парной миграции up", p.down))
		}
	}
	return errors.Join(errs...)
}

func TestMigrationPairs(t *testing.T) {
	t.Parallel()

	require.NoError(t, checkPairs(FS))
}

func TestCheckPairsFindsBrokenSets(t *testing.T) {
	t.Parallel()

	sql := &fstest.MapFile{Data: []byte("SELECT 1;")}
	tests := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{
			name: "up без down",
			fsys: fstest.MapFS{"000001_create_users.up.sql": sql},
			want: "000001_create_users.up.sql",
		},
		{
			name: "повторный номер",
			fsys: fstest.MapFS{
				"000001_create_users.up.sql":   sql,
				"000001_create_users.down.sql": sql,
				"000001_create_items.up.sql":   sql,
			},
			want: "000001_create_items.up.sql",
		},
		{
			name: "имя не по шаблону",
			fsys: fstest.MapFS{"create_users.sql": sql},
			want: "create_users.sql",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkPairs(tt.fsys)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}

	require.NoError(t, checkPairs(fstest.MapFS{
		"000001_create_users.up.sql":   sql,
		"000001_create_users.down.sql": sql,
	}))
}
