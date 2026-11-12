//go:build !darwin

package apple

import "os"

func sourceAvailable(os.FileInfo) error { return nil }
