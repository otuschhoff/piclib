package runtimehost

import "piclib/internal/storage"

type LibraryLock = storage.LibraryLock

func LockLibrary(root string) (*LibraryLock, error) {
	return storage.LockLibrary(root)
}
