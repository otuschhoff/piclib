package drivesync

import (
	"os"
	"strings"
	"testing"
)

func TestDisconnectRejectsLateResumableCapability(t *testing.T) {
	f := fixture(t, true)
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	f.provider.beforePersist = func() {
		if err := f.service.Disconnect(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.Run(f.ctx, p.ID, nil); err == nil {
		t.Fatal("disconnected transfer succeeded")
	}
	entries, err := os.ReadDir(f.service.cfg.SecretDirectory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "upload-") {
			t.Fatal("late upload capability survived disconnect")
		}
	}
	if f.provider.uploads != 0 {
		t.Fatal("disconnected upload wrote payload")
	}
}
