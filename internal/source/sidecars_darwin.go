package source

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type PlannedSidecar struct {
	Path      string
	Signature Signature
}

func (root Root) PlanSidecars(ctx context.Context, name string) (sidecar *PlannedSidecar, issues []string, result error) {
	issues = []string{}
	if err := ctx.Err(); err != nil {
		return nil, issues, err
	}
	if err := Relative(name); err != nil {
		return nil, issues, err
	}
	dir, err := root.planningDirectory()
	if err != nil {
		return nil, issues, err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	parent := path.Dir(name)
	if parent != "." {
		for _, part := range strings.Split(parent, "/") {
			fd, err := unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				return nil, issues, err
			}
			next := os.NewFile(uintptr(fd), part)
			old := dir
			dir = next
			if err := old.Close(); err != nil {
				return nil, issues, err
			}
			stamp, err := directoryStamp(dir)
			if err != nil {
				return nil, issues, err
			}
			if stamp.Identity.Device != root.Identity.Device {
				return nil, issues, fail("mount_boundary", false)
			}
		}
	}
	before, err := directoryStamp(dir)
	if err != nil {
		return nil, issues, err
	}
	base := path.Base(name)
	stem := strings.TrimSuffix(base, path.Ext(base))
	fold := cases.Fold()
	key := func(s string) string { return fold.String(norm.NFC.String(s)) }
	var associated []string
	count := 0
	for {
		names, readErr := dir.Readdirnames(256)
		for _, entry := range names {
			count++
			if count > 10000 {
				return nil, issues, fail("sidecar_directory_entry_limit", false)
			}
			ext := strings.ToLower(path.Ext(entry))
			candidate := strings.TrimSuffix(entry, path.Ext(entry))
			if (ext == ".xmp" || ext == ".aae" || ext == ".thm") && (key(candidate) == key(base) || key(candidate) == key(stem)) {
				if ext == ".xmp" && key(candidate) == key(base) {
					if root.CaseSensitive && norm.NFC.String(candidate) != norm.NFC.String(base) {
						issues = append(issues, "Sidecar basename case requires explicit association: "+entry)
					} else {
						associated = append(associated, path.Join(parent, entry))
					}
				} else {
					issues = append(issues, "Sidecar needs explicit association/format review: "+entry)
				}
				if len(issues)+len(associated) > 32 {
					return nil, issues, fail("sidecar_association_limit", false)
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, issues, readErr
		}
		if err := ctx.Err(); err != nil {
			return nil, issues, err
		}
	}
	if len(associated) > 1 {
		issues = append(issues, "Multiple case/Unicode-equivalent full-filename XMP sidecars require review")
	} else if len(associated) == 1 {
		signature, err := root.Inspect(associated[0])
		if err != nil {
			return nil, issues, err
		}
		sidecar = &PlannedSidecar{associated[0], signature}
	}
	after, err := directoryStamp(dir)
	if err != nil {
		return nil, issues, err
	}
	if before != after {
		return nil, issues, fail("source_changed", false)
	}
	slices.Sort(issues)
	return sidecar, issues, nil
}
