package resourcegen_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
	"github.com/gombit-dev/gombit/framework"
	"github.com/gombit-dev/gombit/resourcegen"
	"github.com/gombit-dev/gombit/scaffold"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

// TestReservesEveryFrameworkOperationID keeps reservedOperationIDs in step with
// what the framework mounts: auth in both modes (email verification and session
// management included) and, in cookie mode, the admin data plane. Huma panics at
// boot on a duplicate operation ID, so every ID the framework registers has to be
// one `make resource` refuses to generate (#579).
func TestReservesEveryFrameworkOperationID(t *testing.T) {
	for _, mode := range []config.AuthMode{config.AuthModeJWT, config.AuthModeCookie} {
		t.Run(string(mode), func(t *testing.T) {
			api := newMountedAPI(t, mode)
			ids := operationIDs(api)
			if len(ids) == 0 {
				t.Fatal("the mounted app registered no operations")
			}
			for _, id := range ids {
				if !resourcegen.IsReservedOperationID(id) {
					t.Errorf("the framework registers operation %q but resourcegen does not reserve it; add it to reservedOperationIDs in resourcegen/reserved.go", id)
				}
			}
		})
	}
}

// TestPlanRejectsReservedOperationID pins the check to the planning phase: a name
// that would mount `get-me` on top of auth's is refused before the feature tree,
// the registry, or the AutoMigrate wiring is touched, instead of producing an app
// that builds and then panics at boot.
func TestPlanRejectsReservedOperationID(t *testing.T) {
	root := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name:     "demo",
		Database: "sqlite",
		WorkDir:  root,
		Stdout:   io.Discard,
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	appDir := filepath.Join(root, "demo")

	_, err := resourcegen.Plan(context.Background(), resourcegen.Options{
		WorkDir:        appDir,
		Name:           "Me",
		Fields:         []string{"title:string:required"},
		SkipMigrations: true,
		Stdout:         io.Discard,
	})
	if err == nil {
		t.Fatal("Plan(Me) error = nil, want an operation-ID collision error")
	}
	if !strings.Contains(err.Error(), `"get-me"`) {
		t.Fatalf("Plan(Me) error = %q, want it to name the colliding operation ID \"get-me\"", err)
	}
	// Nothing was written: the refused plan leaves no feature package behind.
	if _, statErr := os.Stat(filepath.Join(appDir, "internal", "me")); !os.IsNotExist(statErr) {
		t.Fatalf("internal/me must not exist after a refused plan; stat err = %v", statErr)
	}
}

// TestPlanRejectsFrameworkTables pins the table check to the planning phase
// (#468): a resource whose own table, or whose many_to_many join table, is one
// the framework owns is refused before anything is written, --force included.
// Accepted, it builds, and the framework's table is created with the resource's
// columns, so register and login fail.
func TestPlanRejectsFrameworkTables(t *testing.T) {
	root := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name:     "demo",
		Database: "sqlite",
		WorkDir:  root,
		Stdout:   io.Discard,
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	appDir := filepath.Join(root, "demo")
	before := treeContents(t, appDir)

	for _, tc := range []struct {
		name   string
		fields []string
		table  string
		owner  string
	}{
		{"User", []string{"title:string:required"}, "users", "auth.User"},
		{"users", []string{"title:string:required"}, "users", "auth.User"},
		{"Group", []string{"title:string:required"}, "groups", "auth.Group"},
		{"Permission", []string{"title:string:required"}, "permissions", "auth.Permission"},
		{"RefreshToken", []string{"title:string:required"}, "refresh_tokens", "auth.RefreshToken"},
		{"AuthUserGroup", []string{"title:string:required"}, "auth_user_groups", "auth.User"},
		{"StorageClaim", []string{"title:string:required"}, "storage_claims", "storage/claims.Claim"},
		{"FrameworkMigration", []string{"title:string:required"}, "framework_migrations", "migration bookkeeping"},
		{"AuthUser", []string{"title:string:required", "groups:many_to_many:Team"}, "auth_user_groups", "auth.User"},
	} {
		t.Run(tc.name+"/"+tc.table, func(t *testing.T) {
			for _, force := range []bool{false, true} {
				err := resourcegen.Generate(context.Background(), resourcegen.Options{
					WorkDir:        appDir,
					Name:           tc.name,
					Fields:         tc.fields,
					Force:          force,
					SkipMigrations: true,
					Stdout:         io.Discard,
				})
				if err == nil {
					t.Fatalf("Generate(%s, force=%v) error = nil, want a refusal naming table %q", tc.name, force, tc.table)
				}
				if !strings.Contains(err.Error(), strconv.Quote(tc.table)) || !strings.Contains(err.Error(), tc.owner) {
					t.Fatalf("Generate(%s, force=%v) error = %q, want it to name table %q and its owner %s", tc.name, force, err, tc.table, tc.owner)
				}
			}
		})
	}
	if after := treeContents(t, appDir); !maps.Equal(before, after) {
		t.Fatal("a refused make resource changed the app's files")
	}
}

// treeContents reads every file under root, by path.
func treeContents(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(tree, path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatalf("read %s: %v", root, err)
	}
	return files
}

// TestPlanStillScaffoldsNonCollidingNames is the control: an ordinary name maps
// to `get-<pkg>`/`create-<pkg>` IDs the framework does not register, so the new
// check must not turn `make resource` into a refusal for every name.
func TestPlanStillScaffoldsNonCollidingNames(t *testing.T) {
	root := t.TempDir()
	if err := scaffold.Generate(context.Background(), scaffold.Options{
		Name:     "demo",
		Database: "sqlite",
		WorkDir:  root,
		Stdout:   io.Discard,
	}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	appDir := filepath.Join(root, "demo")

	if _, err := resourcegen.Plan(context.Background(), resourcegen.Options{
		WorkDir:        appDir,
		Name:           "Book",
		Fields:         []string{"title:string:required"},
		SkipMigrations: true,
		DryRun:         true,
		Stdout:         io.Discard,
	}); err != nil {
		t.Fatalf("Plan(Book) error = %v, want nil", err)
	}
}

// newMountedAPI builds a real app in the given auth mode so the check reads the
// operation IDs the framework actually registers, not a second hand-written list.
func newMountedAPI(t *testing.T, mode config.AuthMode) huma.API {
	t.Helper()
	db, err := database.Open(config.DatabaseConfig{
		Driver: config.DatabaseDriverSQLite,
		DSN:    "file:" + filepath.Join(t.TempDir(), "operations.db") + "?cache=shared&_fk=1",
	})
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := auth.Migrate(db.DB); err != nil {
		t.Fatalf("auth.Migrate: %v", err)
	}
	cfg := config.DefaultFor(config.EnvironmentTest)
	cfg.HTTP.Addr = "127.0.0.1:0"
	cfg.Auth.JWTSecret = "test-jwt-secret-32-bytes-minimum!"
	cfg.Auth.BcryptCost = bcrypt.MinCost
	cfg.Auth.Mode = mode
	app, err := framework.New(
		framework.WithConfig(cfg),
		framework.WithDatabase(db),
		framework.WithLogger(zap.NewNop()),
		// With a provider, so the external identity routes are mounted too.
		framework.WithAuthIdentityProviders(stubProvider{}),
	)
	if err != nil {
		t.Fatalf("framework.New: %v", err)
	}
	return app.API()
}

// stubProvider is an identity provider that is never called: it mounts the
// external identity routes.
type stubProvider struct{}

func (stubProvider) Name() string { return "stub" }

func (stubProvider) AuthCodeURL(auth.AuthorizationRequest) (string, error) {
	return "", errors.New("stub")
}

func (stubProvider) Exchange(context.Context, auth.ExchangeRequest) (auth.ExternalIdentity, error) {
	return auth.ExternalIdentity{}, errors.New("stub")
}

// operationIDs lists every operation ID registered on api, sorted so a failure
// names one deterministically.
func operationIDs(api huma.API) []string {
	var ids []string
	for _, item := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Put, item.Post, item.Delete, item.Options, item.Head, item.Patch, item.Trace} {
			if op != nil && op.OperationID != "" {
				ids = append(ids, op.OperationID)
			}
		}
	}
	sort.Strings(ids)
	return ids
}
