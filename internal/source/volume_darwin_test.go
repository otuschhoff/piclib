package source

import (
	"testing"
)

func TestStableVolumeBindingRejectsUnknownOrDifferentRoots(t *testing.T) {
	root, _, _ := fixture(t)
	if len(root.VolumeUUID) != 36 {
		t.Fatal("source has no stable volume UUID", root.VolumeUUID)
	}
	for _, test := range []struct {
		name string
		root Root
		ok   bool
	}{
		{"same", root, true},
		{"renumbered", func() Root { r := root; r.Identity.Device++; return r }(), true},
		{"different-volume", func() Root { r := root; r.VolumeUUID = "00000000-0000-0000-0000-000000000001"; return r }(), false},
		{"different-directory", func() Root { r := root; r.Identity.Inode++; return r }(), false},
		{"legacy-same", func() Root { r := root; r.VolumeUUID = ""; return r }(), true},
		{"legacy-renumbered", func() Root { r := root; r.VolumeUUID = ""; r.Identity.Device++; return r }(), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			bound, err := test.root.BindVolume()
			if test.ok {
				if err != nil || bound != root {
					t.Fatal("stable binding failed", bound, err)
				}
			} else if err == nil || Classify(err).Code != "root_changed" {
				t.Fatal("unproven volume or root was adopted", bound, err)
			}
		})
	}
	wrong := root
	wrong.VolumeUUID = "00000000-0000-0000-0000-000000000001"
	if err := wrong.Available(); err == nil || Classify(err).Code != "root_changed" {
		t.Fatal("live root availability ignored the volume UUID", err)
	}
}

func TestStableVolumeSignatureMatching(t *testing.T) {
	base := Signature{Identity: Identity{Device: 1, Inode: 2}, VolumeUUID: "volume-one", Birth: 3, Size: 4, Modified: 5, Changed: 6, Mode: 0600}
	renumbered := base
	renumbered.Identity.Device++
	if !Matches(renumbered, base) || !SameFileIdentity(renumbered, base) {
		t.Fatal("mount-local device number overrode a proven stable identity")
	}
	renumbered.VolumeUUID = "volume-two"
	if Matches(renumbered, base) || SameFileIdentity(renumbered, base) {
		t.Fatal("different volume inherited a file identity")
	}
	legacy := base
	legacy.VolumeUUID = ""
	if !Matches(base, legacy) || !SameFileIdentity(base, legacy) {
		t.Fatal("same-device legacy compatibility lost")
	}
	legacy.Identity.Device++
	if Matches(base, legacy) || SameFileIdentity(base, legacy) {
		t.Fatal("unknown legacy volume trusted across device changes")
	}
}
