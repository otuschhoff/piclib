package preservation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
	"golang.org/x/sys/unix"
)

func publishPath(stage, destination string) error {
	if err := unix.RenameatxNp(unix.AT_FDCWD, stage, unix.AT_FDCWD, destination, unix.RENAME_EXCL); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}
func rebindUploads(ctx context.Context, store *catalog.Store, library string, members []Member) error {
	uploads, err := store.RestoredUploads(ctx)
	if err != nil {
		return err
	}
	payloads := map[string]bool{}
	for _, member := range members {
		if strings.HasPrefix(member.Name, "staging/uploads/") {
			payloads[strings.TrimPrefix(member.Name, "staging/uploads/")] = true
		}
	}
	if len(payloads) != len(uploads) {
		return fmt.Errorf("restored staged-upload inventory differs from database")
	}
	if len(uploads) == 0 {
		return nil
	}
	root, err := source.UploadRoot(library, false)
	if err != nil {
		return err
	}
	for _, upload := range uploads {
		id, err := uuid.Parse(upload.ID)
		if err != nil || id.String() != upload.ID {
			return fmt.Errorf("invalid restored upload identifier")
		}
		name := upload.ID + strings.ToLower(path.Ext(upload.Name))
		if !payloads[name] {
			return fmt.Errorf("missing restored staged-upload payload")
		}
		sig, err := root.Inspect(name)
		if err != nil {
			return err
		}
		verifier := &source.Verifier{}
		verified, err := verifier.Verify(ctx, root, name, sig, nil)
		if err != nil {
			return err
		}
		hash := verified.SHA256
		if hash != upload.SHA256 || sig.Size != upload.Bytes {
			return fmt.Errorf("restored upload checksum mismatch")
		}
		if err := store.RebindRestoredUpload(ctx, upload.ID, hash, sig); err != nil {
			return err
		}
	}
	return nil
}
