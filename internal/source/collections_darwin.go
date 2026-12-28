package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const CollectionClassifier = "piclib-collections-v1"

type Collection struct {
	Path, Type, Evidence, Fingerprint, Classifier string
}

func collectionEvidence(relative, kind string, evidence []string) Collection {
	sort.Strings(evidence)
	text := strings.Join(evidence, "\n")
	sum := sha256.Sum256([]byte(CollectionClassifier + "\n" + kind + "\n" + text))
	return Collection{relative, kind, text, hex.EncodeToString(sum[:]), CollectionClassifier}
}

func namedApple(name string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(name), ".aplibrary"):
		return "aperture"
	case strings.HasSuffix(strings.ToLower(name), ".photoslibrary"):
		return "photos"
	case strings.HasSuffix(strings.ToLower(name), ".photolibrary"):
		return "iphoto"
	}
	return ""
}

func isGooglePhotosDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "google photos", "google fotos", "google フォト", "google фото", "google 相册", "google 相簿", "google 포토", "google zdjęć":
		return true
	}
	return false
}

func isTakeoutArchiveWrapper(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "takeout" || strings.HasPrefix(lower, "takeout-") || strings.HasPrefix(lower, "takeout ")
}

func isTakeoutWrapperChild(name string) bool {
	return isTakeoutArchiveWrapper(name) || isGooglePhotosDir(name)
}

func isSupportedTakeoutImageName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".orf", ".png", ".tif", ".tiff":
		return true
	}
	return false
}

// IsTakeoutZipName reports whether name matches a Google Takeout ZIP archive
// filename (e.g. "takeout-20261130T211648Z-1-003.zip").
func IsTakeoutZipName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasPrefix(lower, "takeout-") || !strings.HasSuffix(lower, ".zip") {
		return false
	}
	return len(lower) > len("takeout-.zip")
}

// takeoutSidecarMatches reports whether entryName is a Google Photos Takeout
// JSON sidecar for any media filename present in names. It handles legacy
// (<media>.json), full (<media>.supplemental-metadata.json), truncated
// (<media>.supplemental-met*.json / .suppl.json / .s.json), and numbered
// duplicate (<stem><ext>[.<prefix>](N).json -> <stem>(N)<ext>) conventions.
func takeoutSidecarMatches(entryName string, names map[string]bool) bool {
	if !strings.HasSuffix(entryName, ".json") {
		return false
	}
	stem := strings.TrimSuffix(entryName, ".json")
	if names[stem] {
		return true
	}
	// Strip optional trailing numbered duplicate suffix like "(1)".
	dupSuffix := ""
	base := stem
	if strings.HasSuffix(base, ")") {
		if open := strings.LastIndexByte(base, '('); open > 0 {
			num := base[open+1 : len(base)-1]
			if len(num) > 0 && len(num) <= 4 {
				allDigits := true
				for i := 0; i < len(num); i++ {
					if num[i] < '0' || num[i] > '9' {
						allDigits = false
						break
					}
				}
				if allDigits {
					dupSuffix = base[open:]
					base = base[:open]
				}
			}
		}
	}
	// Strip ".supplemental-metadata" or any truncated prefix of it (e.g. ".supplemental-metadat", ".suppl", ".s").
	const fullTag = "supplemental-metadata"
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		suffix := base[dot+1:]
		if len(suffix) > 0 && strings.HasPrefix(fullTag, suffix) {
			candidate := base[:dot]
			if dupSuffix == "" && names[candidate] {
				return true
			}
			if dupSuffix != "" {
				ext := path.Ext(candidate)
				numbered := strings.TrimSuffix(candidate, ext) + dupSuffix + ext
				if names[numbered] || names[candidate+dupSuffix] {
					return true
				}
			}
		}
	}
	if dupSuffix != "" {
		ext := path.Ext(base)
		numbered := strings.TrimSuffix(base, ext) + dupSuffix + ext
		if names[numbered] {
			return true
		}
	}
	return false
}

// Classification reads signatures only; it never opens an Apple database.
func collectionAt(ctx context.Context, dir *os.File, relative string) (out *Collection, result error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kind := namedApple(relative)
	if kind != "" || appleDirectory(dir) {
		if kind == "" {
			kind = "apple"
		}
		c := collectionEvidence(relative, kind, []string{"Apple package extension or existing catalog marker detector; schema unsupported"})
		return &c, nil
	}
	product := isGooglePhotosDir(path.Base(relative))
	evidence, limited, err := takeoutEvidence(ctx, dir, relative, 0, product)
	if err != nil {
		return nil, err
	}
	if len(evidence) == 0 && product && !limited && relative != "" {
		parent := path.Dir(relative)
		if parent != "." && isTakeoutArchiveWrapper(path.Base(parent)) {
			evidence, limited, err = takeoutSplitMediaEvidence(ctx, dir, relative, 0)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(evidence) == 0 && !product {
		return nil, nil
	}

	if len(evidence) == 0 {
		kind = "ambiguous"
		evidence = []string{"Google Photos directory name without verified media/metadata signature"}
	} else {
		kind = "google_photos_takeout"
	}
	if limited {
		kind = "ambiguous"
		evidence = append(evidence, "classification evidence budget exceeded; narrow the selected directory")
	}
	c := collectionEvidence(relative, kind, evidence)
	return &c, nil
}

func (root Root) InspectCollection(ctx context.Context, prefix string) (out *Collection, result error) {
	if prefix != "" {
		if err := Relative(prefix); err != nil {
			return nil, err
		}
	}
	if err := root.Available(); err != nil {
		return nil, err
	}
	file, err := root.collectionDirectory(prefix)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	out, result = collectionAt(ctx, file, prefix)
	return out, errors.Join(result, root.Available())
}

func (root Root) collectionDirectory(prefix string) (*os.File, error) {
	file, err := directory(root.Path)
	if err != nil {
		return nil, err
	}
	var pinned unix.Stat_t
	if err = unix.Fstat(int(file.Fd()), &pinned); err != nil || uint64(uint32(pinned.Dev)) != root.Identity.Device || pinned.Ino != root.Identity.Inode {
		return nil, errors.Join(err, fail("root_changed", false), file.Close())
	}
	if err := root.checkVolume(file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if prefix == "" {
		return file, nil
	}
	for _, name := range strings.Split(prefix, "/") {
		var before, opened unix.Stat_t
		err = unix.Fstatat(int(file.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil && (before.Mode&unix.S_IFMT != unix.S_IFDIR || before.Dev != pinned.Dev || before.Flags&unix.SF_DATALESS != 0) {
			err = fail("unsafe_path", false)
		}
		if err != nil {
			return nil, errors.Join(err, file.Close())
		}
		fd, openErr := unix.Openat(int(file.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		closeErr := file.Close()
		if openErr != nil {
			return nil, errors.Join(openErr, closeErr)
		}
		file = os.NewFile(uintptr(fd), name)
		err = unix.Fstat(fd, &opened)
		if err == nil && (opened.Dev != before.Dev || opened.Ino != before.Ino || opened.Flags&unix.SF_DATALESS != 0) {
			err = fail("inventory_changed", true)
		}
		if err != nil || closeErr != nil {
			return nil, errors.Join(err, closeErr, file.Close())
		}
	}
	return file, nil
}

const (
	maxTakeoutProbeDepth    = 3
	maxTakeoutProbeChildren = 256
)

func takeoutEvidence(ctx context.Context, dir *os.File, relative string, depth int, insideProduct bool) (out []string, limited bool, result error) {
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, err
	}
	probe := os.NewFile(uintptr(fd), relative)
	defer func() { result = errors.Join(result, probe.Close()) }()
	entries, err := probe.ReadDir(4097)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	if len(entries) > 4096 {
		entries, limited = entries[:4096], true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	names := map[string]bool{}
	hasWrapperChild := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		names[entry.Name()] = true
		if relative == "" && depth == 0 && (isTakeoutWrapperChild(entry.Name()) || namedApple(entry.Name()) != "") {
			hasWrapperChild = true
		}
	}
	// Allow recursive probing inside a Google Photos/Fotos product directory
	// (up to maxTakeoutProbeDepth) OR when the user linked a Google Photos
	// folder directly as the root (relative == "") and it is not a container
	// holding Takeout wrappers / multiple extracted Takeouts.
	allowRecurse := (insideProduct && depth < maxTakeoutProbeDepth) || (relative == "" && depth == 0 && !hasWrapperChild)
	var children []string
	var parent unix.Stat_t
	if err := unix.Fstat(fd, &parent); err != nil {
		return nil, false, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var before unix.Stat_t
		if err := unix.Fstatat(fd, entry.Name(), &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, false, err
		}
		if before.Dev != parent.Dev || before.Flags&unix.SF_DATALESS != 0 {
			continue
		}
		if before.Mode&unix.S_IFMT == unix.S_IFDIR {
			if allowRecurse && namedApple(entry.Name()) == "" && entry.Name() != ".piclib" && !isTakeoutWrapperChild(entry.Name()) {
				children = append(children, entry.Name())
			}
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".json") || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Size > 64<<10 || before.Size < 2 {
			continue
		}
		if !takeoutSidecarMatches(entry.Name(), names) {
			continue
		}
		child, err := unix.Openat(fd, entry.Name(), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, false, err
		}
		file := os.NewFile(uintptr(child), entry.Name())
		var opened unix.Stat_t
		err = unix.Fstat(child, &opened)
		if err == nil && (opened.Dev != before.Dev || opened.Ino != before.Ino || opened.Size != before.Size || opened.Nlink != 1 || opened.Mode&unix.S_IFMT != unix.S_IFREG || opened.Flags&unix.SF_DATALESS != 0) {
			err = fail("inventory_changed", true)
		}
		var data []byte
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(file, 64<<10+1))
		}
		var after unix.Stat_t
		if err == nil {
			err = unix.Fstat(child, &after)
			if err == nil && (after.Ino != opened.Ino || after.Size != opened.Size || after.Mtim != opened.Mtim || after.Ctim != opened.Ctim || after.Nlink != 1 || after.Flags&unix.SF_DATALESS != 0) {
				err = fail("inventory_changed", true)
			}
		}
		err = errors.Join(err, file.Close())
		if err != nil {
			return nil, false, err
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) != nil || len(fields["title"]) == 0 || (len(fields["photoTakenTime"]) == 0 && len(fields["creationTime"]) == 0) {
			continue
		}
		sum := sha256.Sum256(data)
		return []string{path.Join(relative, entry.Name()) + " sha256=" + hex.EncodeToString(sum[:])}, false, nil
	}
	if len(out) > 0 {
		return out, false, nil
	}
	if len(children) > maxTakeoutProbeChildren {
		children, limited = children[:maxTakeoutProbeChildren], true
	}
	sort.Strings(children)
	for _, name := range children {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var before, opened unix.Stat_t
		if err := unix.Fstatat(fd, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, false, err
		}
		if before.Dev != parent.Dev || before.Mode&unix.S_IFMT != unix.S_IFDIR || before.Flags&unix.SF_DATALESS != 0 {
			return nil, false, fail("inventory_changed", true)
		}
		child, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, false, err
		}
		file := os.NewFile(uintptr(child), name)
		if err := unix.Fstat(child, &opened); err != nil {
			return nil, false, errors.Join(err, file.Close())
		}
		if opened.Dev != before.Dev || opened.Ino != before.Ino || opened.Flags&unix.SF_DATALESS != 0 {
			return nil, false, errors.Join(fail("inventory_changed", true), file.Close())
		}
		evidence, limit, probeErr := takeoutEvidence(ctx, file, path.Join(relative, name), depth+1, insideProduct || relative == "")
		probeErr = errors.Join(probeErr, file.Close())
		if probeErr != nil {
			return nil, false, probeErr
		}
		if len(evidence) > 0 {
			return evidence, limit, nil
		}
		limited = limited || limit
	}
	return out, limited, nil
}

// takeoutSplitMediaEvidence recognizes a split Google Takeout part such as
// "Takeout 8/Google Fotos/Fotos von 2026/*.jpg" whose JSON sidecars were
// placed in sibling Takeout parts by Google's archive splitter.
func takeoutSplitMediaEvidence(ctx context.Context, dir *os.File, relative string, depth int) (out []string, limited bool, result error) {
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, err
	}
	probe := os.NewFile(uintptr(fd), relative)
	defer func() { result = errors.Join(result, probe.Close()) }()
	entries, err := probe.ReadDir(4097)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	if len(entries) > 4096 {
		entries, limited = entries[:4096], true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var parent unix.Stat_t
	if err := unix.Fstat(fd, &parent); err != nil {
		return nil, false, err
	}
	var children []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var before unix.Stat_t
		if err := unix.Fstatat(fd, entry.Name(), &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, false, err
		}
		if before.Dev != parent.Dev || before.Flags&unix.SF_DATALESS != 0 {
			continue
		}
		if before.Mode&unix.S_IFMT == unix.S_IFDIR {
			if depth < maxTakeoutProbeDepth && namedApple(entry.Name()) == "" && entry.Name() != ".piclib" && !isTakeoutWrapperChild(entry.Name()) {
				children = append(children, entry.Name())
			}
			continue
		}
		if before.Mode&unix.S_IFMT == unix.S_IFREG && before.Nlink == 1 && before.Size > 0 && isSupportedTakeoutImageName(entry.Name()) {
			return []string{"split Takeout part media: " + path.Join(relative, entry.Name()) + " size=" + strconv.FormatInt(before.Size, 10)}, false, nil
		}
	}
	if len(children) > maxTakeoutProbeChildren {
		children, limited = children[:maxTakeoutProbeChildren], true
	}
	for _, name := range children {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var before, opened unix.Stat_t
		if err := unix.Fstatat(fd, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, false, err
		}
		if before.Dev != parent.Dev || before.Mode&unix.S_IFMT != unix.S_IFDIR || before.Flags&unix.SF_DATALESS != 0 {
			return nil, false, fail("inventory_changed", true)
		}
		child, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, false, err
		}
		file := os.NewFile(uintptr(child), name)
		if err := unix.Fstat(child, &opened); err != nil {
			return nil, false, errors.Join(err, file.Close())
		}
		if opened.Dev != before.Dev || opened.Ino != before.Ino || opened.Flags&unix.SF_DATALESS != 0 {
			return nil, false, errors.Join(fail("inventory_changed", true), file.Close())
		}
		evidence, limit, probeErr := takeoutSplitMediaEvidence(ctx, file, path.Join(relative, name), depth+1)
		probeErr = errors.Join(probeErr, file.Close())
		if probeErr != nil {
			return nil, false, probeErr
		}
		if len(evidence) > 0 {
			return evidence, limit, nil
		}
		limited = limited || limit
	}
	return out, limited, nil
}
