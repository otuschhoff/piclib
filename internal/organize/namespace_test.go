package organize

import (
	"strings"
	"testing"
)

func TestReservedPublicationNamespacesCannotBeSelected(t *testing.T) {
	for _, prefix := range []string{".piclib", ".PICLIB-cache", "Photos/.piclib-recovery", "Photos/.piclib-copy-example"} {
		t.Run(prefix, func(t *testing.T) {
			o := options()
			o.Prefix = prefix
			if _, err := Build([]File{testFile()}, o); err == nil || !strings.Contains(err.Error(), "reserved Piclib namespace") {
				t.Fatal("reserved prefix not specifically rejected", err)
			}
		})
	}
}
