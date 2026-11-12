package apple

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func sourceAvailable(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot verify macOS file availability")
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return fmt.Errorf("offline/dataless source entry detected; Piclib will not hydrate it; provide an explicitly downloaded closed copy")
	}
	return nil
}
