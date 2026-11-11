package worker

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var procInfo struct {
	sync.Once
	call func(int32, int32, uint64, unsafe.Pointer, int32) int32
	err  error
}

func residentBytes(pid int) (uint64, error) {
	procInfo.Do(func() {
		var library uintptr
		library, procInfo.err = purego.Dlopen("/usr/lib/libproc.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if procInfo.err == nil {
			purego.RegisterLibFunc(&procInfo.call, library, "proc_pidinfo")
		}
	})
	if procInfo.err != nil {
		return 0, procInfo.err
	}
	// proc_taskinfo is 6 uint64s followed by 12 int32s; resident_size is the second field.
	var info [96]byte
	got := procInfo.call(int32(pid), 4, 0, unsafe.Pointer(&info[0]), int32(len(info)))
	runtime.KeepAlive(&info)
	if got != int32(len(info)) {
		return 0, fmt.Errorf("proc_pidinfo(%d) returned %d bytes", pid, got)
	}
	return binary.LittleEndian.Uint64(info[8:16]), nil
}
