package drivesync

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestConfiguredSecretOverrideRejectsExistingSourceBeforeCreatingDirectory(t *testing.T) {
	for _, kind := range []string{"managed", "reference"} {
		t.Run(kind, func(t *testing.T) {
			f := fixture(t, false)
			if kind == "reference" {
				if err := f.store.ConfigureRoot(f.ctx, f.root.ID, f.root.Revision, kind, false); err != nil {
					t.Fatal(err)
				}
			}
			cfg := f.service.cfg
			cfg.OAuthConfigPath = filepath.Join(f.base, "trusted-config-not-read-before-root-fence.json")
			cfg.SecretDirectory = filepath.Join(f.root.Source.Path, "must-not-be-created")
			if _, err := New(cfg); !errors.Is(err, catalog.ErrRootOverlap) {
				t.Fatalf("secret override captured %s root: %v", kind, err)
			}
			if _, err := os.Lstat(cfg.SecretDirectory); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("rejected secret override mutated an existing source")
			}
		})
	}
}
