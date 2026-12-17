package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const module = "github.com/mgfan1/gophkeeper"

var clientPackages = []string{
	"cmd/gophkeeper",
	"internal/crypto",
	"internal/vault",
	"internal/otp",
	"internal/client",
	"internal/session",
	"internal/cli",
	"internal/tui",
}

type listedPackage struct {
	ImportPath string
	ForTest    string
	GoFiles    []string
	CgoFiles   []string
	Deps       []string
}

type rule struct {
	why      string
	owner    func(pkg string) bool
	bans     func(dep string) bool
	codeOnly bool
}

var rules = []rule{
	{
		why:      "domain использует только стандартную библиотеку",
		owner:    is("internal/domain"),
		bans:     func(dep string) bool { return !isStd(dep) },
		codeOnly: true,
	},
	{
		why:      "account использует только стандартную библиотеку",
		owner:    is("internal/account"),
		bans:     func(dep string) bool { return !isStd(dep) },
		codeOnly: true,
	},
	{
		why:      "flagtext использует только стандартную библиотеку",
		owner:    is("internal/flagtext"),
		bans:     func(dep string) bool { return !isStd(dep) },
		codeOnly: true,
	},
	{
		why:      "app зависит только от domain и стандартной библиотеки",
		owner:    is("internal/server/app"),
		bans:     func(dep string) bool { return !isStd(dep) && dep != module+"/internal/domain" },
		codeOnly: true,
	},
	{
		why:   "хранилище не зависит от транспорта",
		owner: is("internal/server/storage/postgres"),
		bans:  under(module + "/internal/server/grpcapi"),
	},
	{
		why:   "транспорт не зависит от хранилища",
		owner: is("internal/server/grpcapi"),
		bans:  under(module + "/internal/server/storage"),
	},
	{
		why:   "клиент не зависит от сервера",
		owner: isClient,
		bans:  isServer,
	},
	{
		why:   "сервер не зависит от клиента",
		owner: isServer,
		bans:  isClient,
	},
	{
		why:   "crypto не знает про gRPC, proto и записи клиента",
		owner: is("internal/crypto"),
		bans: func(dep string) bool {
			return under(module+"/internal/proto")(dep) ||
				under(module+"/internal/vault")(dep) ||
				under("google.golang.org/grpc")(dep) ||
				under("google.golang.org/protobuf")(dep)
		},
	},
}

func TestModuleLayers(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go не найден в PATH")
	}

	root := filepath.Join("..", "..")
	require.NoError(t, statModuleFiles(root))

	var stderr bytes.Buffer
	list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-test", "-json", "./...")
	list.Dir = root
	list.Stderr = &stderr
	out, err := list.Output()
	require.NoError(t, err, stderr.String())

	pkgs, err := decodePackages(bytes.NewReader(out))
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(pkgs, func(p listedPackage) bool {
		return p.ImportPath == module+"/internal/archtest"
	}), "go list не вернул пакеты модуля")

	assert.Empty(t, violations(pkgs))
}

func TestViolations(t *testing.T) {
	t.Parallel()

	m := func(rel string) string { return module + "/" + rel }
	testVariant := func(rel string) string { return m(rel) + " [" + m(rel) + ".test]" }
	withDoc := []string{"doc.go"}

	tests := []struct {
		name string
		pkgs []listedPackage
		want []string
	}{
		{
			name: "domain зависит от стороннего модуля",
			pkgs: []listedPackage{{ImportPath: m("internal/domain"), GoFiles: withDoc, Deps: []string{"errors", "github.com/jackc/pgx/v5"}}},
			want: []string{"internal/domain зависит от github.com/jackc/pgx/v5"},
		},
		{
			name: "тесты domain используют testify",
			pkgs: []listedPackage{
				{ImportPath: m("internal/domain"), GoFiles: withDoc, Deps: []string{"errors"}},
				{ImportPath: testVariant("internal/domain"), ForTest: m("internal/domain"), Deps: []string{"github.com/stretchr/testify/assert"}},
				{ImportPath: m("internal/domain.test"), Deps: []string{m("internal/domain"), "testing"}},
			},
		},
		{
			name: "account зависит от domain",
			pkgs: []listedPackage{{ImportPath: m("internal/account"), GoFiles: withDoc, Deps: []string{"regexp", m("internal/domain")}}},
			want: []string{"internal/account зависит от internal/domain"},
		},
		{
			name: "app зависит от хранилища",
			pkgs: []listedPackage{{
				ImportPath: m("internal/server/app"),
				GoFiles:    withDoc,
				Deps:       []string{"context", m("internal/domain"), m("internal/server/storage/postgres")},
			}},
			want: []string{"internal/server/app зависит от internal/server/storage/postgres"},
		},
		{
			name: "хранилище зависит от транспорта",
			pkgs: []listedPackage{{ImportPath: m("internal/server/storage/postgres"), GoFiles: withDoc, Deps: []string{m("internal/server/grpcapi")}}},
			want: []string{"internal/server/storage/postgres зависит от internal/server/grpcapi"},
		},
		{
			name: "транспорт зависит от хранилища",
			pkgs: []listedPackage{{ImportPath: m("internal/server/grpcapi"), GoFiles: withDoc, Deps: []string{m("internal/server/storage/postgres")}}},
			want: []string{"internal/server/grpcapi зависит от internal/server/storage/postgres"},
		},
		{
			name: "клиент зависит от сервера",
			pkgs: []listedPackage{{ImportPath: m("internal/cli"), GoFiles: withDoc, Deps: []string{m("internal/server/config")}}},
			want: []string{"internal/cli зависит от internal/server/config"},
		},
		{
			name: "только тест клиента зависит от сервера",
			pkgs: []listedPackage{
				{ImportPath: m("internal/cli"), GoFiles: withDoc, Deps: []string{"fmt"}},
				{ImportPath: testVariant("internal/cli"), ForTest: m("internal/cli"), Deps: []string{m("internal/server/config")}},
			},
			want: []string{"internal/cli зависит от internal/server/config"},
		},
		{
			name: "внешний тест клиента зависит от domain",
			pkgs: []listedPackage{{
				ImportPath: m("internal/vault_test") + " [" + m("internal/vault") + ".test]",
				ForTest:    m("internal/vault"),
				Deps:       []string{m("internal/domain")},
			}},
			want: []string{"internal/vault зависит от internal/domain"},
		},
		{
			name: "тестовый бинарь клиента зависит от сервера",
			pkgs: []listedPackage{{ImportPath: m("internal/session.test"), Deps: []string{m("internal/server/app")}}},
			want: []string{"internal/session зависит от internal/server/app"},
		},
		{
			name: "команда клиента зависит от сервера",
			pkgs: []listedPackage{{ImportPath: m("cmd/gophkeeper"), GoFiles: withDoc, Deps: []string{m("internal/server")}}},
			want: []string{"cmd/gophkeeper зависит от internal/server"},
		},
		{
			name: "команда сервера зависит от клиента",
			pkgs: []listedPackage{{ImportPath: m("cmd/server"), GoFiles: withDoc, Deps: []string{m("internal/cli")}}},
			want: []string{"cmd/server зависит от internal/cli"},
		},
		{
			name: "сервер зависит от клиента",
			pkgs: []listedPackage{{ImportPath: m("internal/server/grpcapi"), GoFiles: withDoc, Deps: []string{m("internal/vault")}}},
			want: []string{"internal/server/grpcapi зависит от internal/vault"},
		},
		{
			name: "crypto зависит от proto и gRPC",
			pkgs: []listedPackage{{
				ImportPath: m("internal/crypto"),
				GoFiles:    withDoc,
				Deps:       []string{"google.golang.org/grpc", m("internal/proto")},
			}},
			want: []string{
				"internal/crypto зависит от google.golang.org/grpc",
				"internal/crypto зависит от internal/proto",
			},
		},
		{
			name: "тест crypto зависит от vault и domain",
			pkgs: []listedPackage{
				{ImportPath: m("internal/crypto"), GoFiles: withDoc},
				{
					ImportPath: testVariant("internal/crypto"),
					ForTest:    m("internal/crypto"),
					GoFiles:    withDoc,
					Deps:       []string{m("internal/vault"), m("internal/domain")},
				},
			},
			want: []string{
				"internal/crypto зависит от internal/domain",
				"internal/crypto зависит от internal/vault",
			},
		},
		{
			name: "тесты e2e зависят от сервера и клиента",
			pkgs: []listedPackage{
				{ImportPath: m("internal/e2e")},
				{ImportPath: testVariant("internal/e2e"), ForTest: m("internal/e2e"), Deps: []string{m("internal/server"), m("internal/cli")}},
			},
		},
		{
			name: "файл не из тестов в e2e",
			pkgs: []listedPackage{{ImportPath: m("internal/e2e"), GoFiles: []string{"doc.go"}}},
			want: []string{"internal/e2e: в пакете только тесты, а есть doc.go"},
		},
		{
			name: "пакет без doc.go",
			pkgs: []listedPackage{{ImportPath: m("internal/vault"), GoFiles: []string{"vault.go"}}},
			want: []string{"internal/vault: нет doc.go"},
		},
		{
			name: "сторонние пакеты не проверяются",
			pkgs: []listedPackage{{ImportPath: "github.com/stretchr/testify/assert", GoFiles: []string{"assertions.go"}, Deps: []string{"github.com/davecgh/go-spew/spew"}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := violations(tt.pkgs)

			require.Len(t, got, len(tt.want), "%v", got)
			for i, want := range tt.want {
				assert.Contains(t, got[i], want)
			}
		})
	}
}

func statModuleFiles(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && (strings.HasSuffix(path, ".go") || d.Name() == "go.mod") {
			_, err = os.Stat(path)
		}
		return err
	})
}

func decodePackages(r io.Reader) ([]listedPackage, error) {
	dec := json.NewDecoder(r)
	var pkgs []listedPackage
	for {
		var p listedPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return pkgs, nil
		}
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
}

func violations(pkgs []listedPackage) []string {
	var found []string
	for _, p := range pkgs {
		owner, ok := ownerOf(p)
		if !ok {
			continue
		}
		base := isBase(p)
		if base {
			found = append(found, fileProblems(owner, p)...)
		}
		for _, dep := range p.Deps {
			dep = basePath(dep)
			if dep == owner {
				continue
			}
			for _, r := range rules {
				if r.codeOnly && !base {
					continue
				}
				if r.owner(owner) && r.bans(dep) {
					found = append(found, fmt.Sprintf("%s зависит от %s: %s", short(owner), short(dep), r.why))
				}
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func ownerOf(p listedPackage) (string, bool) {
	path := basePath(p.ImportPath)
	if p.ForTest != "" {
		path = p.ForTest
	}
	path = strings.TrimSuffix(path, ".test")
	return path, under(module)(path)
}

func isBase(p listedPackage) bool {
	return p.ForTest == "" && !strings.Contains(p.ImportPath, " ") && !strings.HasSuffix(p.ImportPath, ".test")
}

func fileProblems(pkg string, p listedPackage) []string {
	files := slices.Concat(p.GoFiles, p.CgoFiles)
	if len(files) == 0 {
		return nil
	}
	if pkg == module+"/internal/e2e" {
		return []string{short(pkg) + ": в пакете только тесты, а есть " + files[0]}
	}
	if !slices.Contains(files, "doc.go") {
		return []string{short(pkg) + ": нет doc.go"}
	}
	return nil
}

func basePath(importPath string) string {
	path, _, _ := strings.Cut(importPath, " ")
	return path
}

func short(path string) string {
	if rel, ok := strings.CutPrefix(path, module+"/"); ok {
		return rel
	}
	return path
}

func isStd(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func is(rel string) func(string) bool {
	return func(pkg string) bool { return pkg == module+"/"+rel }
}

func under(prefix string) func(string) bool {
	return func(path string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
}

func isClient(path string) bool {
	return slices.ContainsFunc(clientPackages, func(rel string) bool { return under(module + "/" + rel)(path) })
}

func isServer(path string) bool {
	return under(module+"/internal/server")(path) || under(module+"/internal/domain")(path) ||
		under(module+"/cmd/server")(path)
}
