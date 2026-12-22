package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type DirectoryStamp struct {
	Identity                 Identity
	Birth, Modified, Changed int64
	Mode                     uint32
}
type DestinationDirectory struct {
	Path  string
	Stamp DirectoryStamp
}
type DestinationIssue struct{ Path, Code string }
type DestinationState struct {
	Directories    []DestinationDirectory
	Collisions     []string
	Issues         []DestinationIssue
	AvailableBytes int64
	ReadOnly       bool
	NameBytes      int
}
type destinationNode struct {
	path     string
	children map[string]*destinationNode
	leaf     bool
}

func directoryStamp(file *os.File) (DirectoryStamp, error) {
	info, err := file.Stat()
	if err != nil {
		return DirectoryStamp{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return DirectoryStamp{}, fail("identity_unavailable", false)
	}
	if !info.IsDir() {
		return DirectoryStamp{}, fail("unsafe_path", false)
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return DirectoryStamp{}, fail("source_offline", true)
	}
	return DirectoryStamp{Identity: Identity{uint64(uint32(stat.Dev)), stat.Ino}, Birth: stat.Birthtimespec.Nano(), Modified: stat.Mtimespec.Nano(), Changed: stat.Ctimespec.Nano(), Mode: uint32(stat.Mode)}, nil
}
func (root Root) planningDirectory() (*os.File, error) {
	if err := root.Available(); err != nil {
		return nil, err
	}
	file, err := directory(root.Path)
	if err != nil {
		return nil, err
	}
	stamp, err := directoryStamp(file)
	if err == nil && stamp.Identity != root.Identity {
		err = fail("root_changed", false)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func (root Root) InspectDestination(ctx context.Context, paths []string) (state DestinationState, result error) {
	state = DestinationState{Directories: []DestinationDirectory{}, Collisions: []string{}, Issues: []DestinationIssue{}}
	if err := ctx.Err(); err != nil {
		return state, err
	}
	if len(paths) > 40000 {
		return state, fmt.Errorf("destination preview supports at most 40000 paths")
	}
	tree := &destinationNode{children: map[string]*destinationNode{}}
	for _, name := range paths {
		if err := Relative(name); err != nil {
			return state, err
		}
		parts := strings.Split(name, "/")
		if len(parts) > 128 {
			return state, fmt.Errorf("destination depth exceeds 128")
		}
		node := tree
		for i, part := range parts {
			if node.leaf {
				return state, fmt.Errorf("planned file is also a destination directory")
			}
			if node.children[part] == nil {
				node.children[part] = &destinationNode{path: strings.Join(parts[:i+1], "/"), children: map[string]*destinationNode{}}
			}
			node = node.children[part]
		}
		if node.leaf || len(node.children) > 0 {
			return state, fmt.Errorf("duplicate destination or file/directory collision")
		}
		node.leaf = true
	}
	file, err := root.planningDirectory()
	if err != nil {
		return state, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &fs); err != nil {
		return state, err
	}
	if fs.Bsize == 0 || fs.Bavail > math.MaxInt64/uint64(fs.Bsize) {
		return state, fmt.Errorf("invalid destination space report")
	}
	state.AvailableBytes = int64(fs.Bavail * uint64(fs.Bsize))
	state.ReadOnly = fs.Flags&unix.MNT_RDONLY != 0
	state.NameBytes = unix.NAME_MAX
	count := 0
	key := func(name string) string { return cases.Fold().String(norm.NFC.String(name)) }
	var issueLeaves func(*destinationNode, string)
	issueLeaves = func(node *destinationNode, code string) {
		if node.leaf {
			state.Issues = append(state.Issues, DestinationIssue{node.path, code})
		}
		for _, child := range node.children {
			issueLeaves(child, code)
		}
	}
	var visit func(*os.File, *destinationNode) error
	visit = func(dir *os.File, node *destinationNode) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		before, err := directoryStamp(dir)
		if err != nil {
			return err
		}
		if before.Identity.Device != root.Identity.Device {
			return fail("mount_boundary", false)
		}
		if len(node.children) == 0 {
			state.Directories = append(state.Directories, DestinationDirectory{node.path, before})
			return nil
		}
		names := map[string][]string{}
		local := 0
		for {
			entries, err := dir.Readdirnames(256)
			for _, name := range entries {
				local++
				count++
				if local > 25000 || count > 250000 {
					return fail("destination_directory_entry_limit", false)
				}
				names[key(name)] = append(names[key(name)], name)
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		state.Directories = append(state.Directories, DestinationDirectory{node.path, before})
		children := make([]string, 0, len(node.children))
		for name := range node.children {
			children = append(children, name)
		}
		slices.Sort(children)
		for _, name := range children {
			child := node.children[name]
			matches := names[key(name)]
			if len(matches) > 1 {
				issueLeaves(child, "ambiguous_case_or_unicode_destination")
				continue
			}
			if len(matches) == 0 {
				if err := unix.Faccessat(int(dir.Fd()), ".", unix.W_OK, 0); err != nil {
					if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EROFS) {
						issueLeaves(child, "destination_not_writable")
						continue
					}
					return err
				}
				continue
			}
			if child.leaf {
				state.Collisions = append(state.Collisions, child.path)
				continue
			}
			actual := matches[0]
			if actual != name && root.CaseSensitive {
				issueLeaves(child, "destination_directory_case_or_normalization_mismatch")
				continue
			}
			var stat unix.Stat_t
			if err := unix.Fstatat(int(dir.Fd()), actual, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Flags&unix.SF_DATALESS != 0 {
				issueLeaves(child, "unsafe_or_offline_destination_directory")
				continue
			}
			fd, err := unix.Openat(int(dir.Fd()), actual, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			next := os.NewFile(uintptr(fd), actual)
			opened, checkErr := directoryStamp(next)
			if checkErr == nil && (opened.Identity != (Identity{Device: uint64(uint32(stat.Dev)), Inode: stat.Ino}) || opened.Birth != stat.Btim.Nano()) {
				checkErr = fail("source_changed", false)
			}
			if checkErr == nil {
				checkErr = visit(next, child)
			}
			if err := errors.Join(checkErr, next.Close()); err != nil {
				return err
			}
		}
		after, err := directoryStamp(dir)
		if err != nil {
			return err
		}
		if before != after {
			return fail("source_changed", false)
		}
		return nil
	}
	if err := visit(file, tree); err != nil {
		return state, err
	}
	if err := root.Available(); err != nil {
		return state, err
	}
	slices.Sort(state.Collisions)
	slices.SortFunc(state.Issues, func(a, b DestinationIssue) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Code, b.Code)
	})
	return state, nil
}
