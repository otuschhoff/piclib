package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDeviceRepairIntentAuthorityAndHashPolicy(t *testing.T) {
	s, state := testStore(t)
	probed, err := source.Authorize(t.TempDir(), state)
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.AuthorizeRoot(t.Context(), probed)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"editor", "viewer"} {
		t.Run(role, func(t *testing.T) {
			principal := testPrincipal(t, s, "repair-"+role, role)
			if _, err := s.CreateDeviceRepairScan(principalContext(principal), root, "denied-device-repair-"+role); !errors.Is(err, ErrForbidden) {
				t.Fatal("non-owner could approve catalog repair", err)
			}
		})
	}
	unknown := root
	unknown.Source.VolumeUUID = ""
	if _, err := s.CreateDeviceRepairScan(t.Context(), unknown, "unknown-volume-repair"); !errors.Is(err, ErrInvariant) {
		t.Fatal("repair accepted an untrusted volume", err)
	}
	id, err := s.CreateDeviceRepairScan(t.Context(), root, "approved-repair-intent")
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Scan(t.Context(), id)
	if err != nil || !run.ForceHash || !run.RepairDeviceChanges {
		t.Fatal("repair policy was not persisted", run, err)
	}
	replayed, err := s.CreateDeviceRepairScan(t.Context(), root, "approved-repair-intent")
	if err != nil || replayed != id {
		t.Fatal("identical repair replay was not idempotent", replayed, err)
	}
	if _, err := s.CreateScan(t.Context(), root, "approved-repair-intent", true); !errors.Is(err, ErrConflict) {
		t.Fatal("ordinary forced scan reused a repair approval", err)
	}
}

func TestRootVolumeReopenRebindsOnlyProvenVolumes(t *testing.T) {
	for _, mode := range []string{"stable-renumbered", "legacy-same", "legacy-renumbered", "different-volume", "different-directory"} {
		t.Run(mode, func(t *testing.T) {
			s, state := testStore(t)
			path := filepath.Join(t.TempDir(), "photos")
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			probed, err := source.Authorize(path, state)
			if err != nil {
				t.Fatal(err)
			}
			grant, err := s.AuthorizeRoot(t.Context(), probed)
			if err != nil {
				t.Fatal(err)
			}
			device, inode, volume := probed.Identity.Device, probed.Identity.Inode, probed.VolumeUUID
			switch mode {
			case "stable-renumbered":
				device++
			case "legacy-same":
				volume = ""
			case "legacy-renumbered":
				device++
				volume = ""
			case "different-volume":
				volume = "00000000-0000-0000-0000-000000000001"
			case "different-directory":
				inode++
			}
			if _, err := s.db.ExecContext(t.Context(), "UPDATE authorized_roots SET device=?,inode=?,volume_uuid=? WHERE root_id=?", strconv.FormatUint(device, 10), strconv.FormatUint(inode, 10), volume, grant.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(t.Context(), state)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			got, err := reopened.AuthorizedRoot(t.Context(), grant.ID)
			if err != nil || got.Revision != grant.Revision || !got.Active {
				t.Fatal("binding changed authority", got, err)
			}
			if mode == "stable-renumbered" || mode == "legacy-same" {
				if got.Source != probed || got.Source.Available() != nil {
					t.Fatal("proven root did not retain its stable identity", got.Source)
				}
			} else if got.Source.Identity.Device != device || got.Source.Identity.Inode != inode || got.Source.VolumeUUID != volume || got.Source.Available() == nil {
				t.Fatal("unknown or different root was silently adopted", got.Source)
			}
		})
	}
}
