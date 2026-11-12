//go:build !darwin

package catalog

import (
	"fmt"
	"os"
)

func checkLocalFilesystem(string) error {
	return fmt.Errorf("catalog filesystem/locking certification is currently macOS-only")
}

func checkCatalogFile(os.FileInfo) error {
	return fmt.Errorf("catalog file availability certification is currently macOS-only")
}
