package testutil

import (
	"runtime"
	"testing"
)

func TestWaitForFinalOutputAtExit(t *testing.T) {
	const marker = "PICLIB_GRID_REPORT "
	for i := 0; i < 100; i++ {
		p := &RuntimeProcess{done: make(chan struct{})}
		go func() {
			runtime.Gosched()
			p.output.Write([]byte(marker + "{}\n"))
			close(p.done)
		}()
		p.WaitFor(t, marker)
		p.Wait(t)
	}
}
