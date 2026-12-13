package takeoutarchive

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrUnsupported = errors.New("unsupported archive feature or format")
	ErrInvalid     = errors.New("invalid or unsafe archive")
	ErrLimit       = errors.New("archive limit exceeded")
	ErrParts       = errors.New("incomplete or invalid declared parts")
	ErrDestination = errors.New("destination must be empty and private")
)

// Part numbers are one-based and contiguous. Name is a unique, safe basename
// identifying the source, never an output path. Size must exactly match Reader.
type Part struct {
	Number int
	Name   string
	Reader io.ReaderAt
	Size   int64
}

// Limits are aggregate unless named MaxFileBytes, MaxPathBytes, MaxNameBytes,
// or MaxDepth. MaxNameBytes bounds each individual path component.
// MaxCompressionRatio is an integer expanded/compressed payload ratio.
type Limits struct {
	MaxParts            int
	MaxEntries          int
	MaxDirectories      int
	MaxFileBytes        uint64
	MaxExpandedBytes    uint64
	MaxCompressedBytes  int64
	MaxMetadataBytes    int64
	MaxCompressionRatio uint64
	MaxPathBytes        int
	MaxNameBytes        int
	MaxDepth            int
}

func DefaultLimits() Limits {
	return Limits{
		MaxParts: 64, MaxEntries: 100_000, MaxDirectories: 100_000, MaxFileBytes: 512 << 20,
		MaxExpandedBytes: 4 << 30, MaxCompressedBytes: 2 << 30,
		MaxMetadataBytes:    32 << 20,
		MaxCompressionRatio: 100, MaxPathBytes: 1024, MaxNameBytes: 255, MaxDepth: 32,
	}
}

type PartEvidence struct {
	Number int
	Name   string
	Size   int64
	SHA256 string
}

// EntryEvidence inventories explicit archive entries, not implicit directories.
// Directory SHA256 is the hash of empty content; Path has no trailing slash.
type EntryEvidence struct {
	Path      string
	Directory bool
	Part      int
	Size      uint64
	SHA256    string
}

// Report is populated only on complete success. ManifestSHA256 hashes the JSON
// encoding of this report with ManifestSHA256 empty. All inventories are sorted.
type Report struct {
	Complete       bool
	ExpectedParts  int
	Parts          []PartEvidence
	Entries        []EntryEvidence
	ExpandedBytes  uint64
	ManifestSHA256 string
}

type plannedEntry struct {
	file *zip.File
	path string
	part int
	dir  bool
}

type pathNode struct {
	path     string
	dir      bool
	explicit bool
}

// Extract preflights every part before writing any file. Errors always return a
// zero Report, even when some files have already been written into destination.
func Extract(ctx context.Context, destination *os.Root, expectedParts int, parts []Part, limits Limits) (Report, error) {
	report, err := extract(ctx, destination, expectedParts, parts, limits)
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func extract(ctx context.Context, root *os.Root, expected int, input []Part, l Limits) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if l == (Limits{}) {
		l = DefaultLimits()
	}
	if l.MaxParts <= 0 || l.MaxEntries <= 0 || l.MaxDirectories <= 0 || l.MaxFileBytes == 0 ||
		l.MaxExpandedBytes == 0 || l.MaxCompressedBytes <= 0 ||
		l.MaxMetadataBytes <= 0 ||
		l.MaxCompressionRatio == 0 || l.MaxPathBytes <= 0 || l.MaxNameBytes <= 0 || l.MaxDepth <= 0 ||
		l.MaxFileBytes > math.MaxInt64 || l.MaxExpandedBytes > math.MaxInt64 {
		return Report{}, fmt.Errorf("%w: limits must be positive and byte limits fit int64", ErrLimit)
	}
	if expected <= 0 || expected > l.MaxParts || len(input) != expected {
		return Report{}, ErrParts
	}
	parts := append([]Part(nil), input...)
	sort.Slice(parts, func(i, j int) bool { return parts[i].Number < parts[j].Number })
	names := make(map[string]bool)
	var compressed int64
	for i, p := range parts {
		if p.Number != i+1 || p.Reader == nil {
			return Report{}, ErrParts
		}
		if _, _, err := safePath(p.Name, l); err != nil || strings.Contains(p.Name, "/") {
			return Report{}, fmt.Errorf("%w: unsafe part name", ErrParts)
		}
		key := pathKey(p.Name)
		if names[key] {
			return Report{}, fmt.Errorf("%w: duplicate part name", ErrParts)
		}
		names[key] = true
		if p.Size <= 0 || p.Size > l.MaxCompressedBytes-compressed {
			return Report{}, fmt.Errorf("%w: compressed input bytes", ErrLimit)
		}
		compressed += p.Size
	}
	if err := checkDestination(root); err != nil {
		return Report{}, err
	}

	report := Report{ExpectedParts: expected}
	var plan []plannedEntry
	nodes := make(map[string]pathNode)
	directoryCount := 0
	var expanded uint64
	entryCount := 0
	remainingMetadata := l.MaxMetadataBytes
	for _, p := range parts {
		hash, err := hashPart(ctx, p)
		if err != nil {
			return Report{}, fmt.Errorf("part %d: %w", p.Number, err)
		}
		reader := contextReaderAt{ctx, p.Reader}
		count, err := checkZIP(reader, p.Size, l.MaxEntries-entryCount, l.MaxPathBytes, &remainingMetadata)
		if err != nil {
			return Report{}, fmt.Errorf("part %d: %w", p.Number, err)
		}
		entryCount += count
		zr, err := zip.NewReader(reader, p.Size)
		if err != nil {
			return Report{}, fmt.Errorf("part %d: %w: %w", p.Number, ErrInvalid, err)
		}
		if len(zr.File) != count {
			return Report{}, fmt.Errorf("%w: directory count", ErrInvalid)
		}
		for _, f := range zr.File {
			if err := ctx.Err(); err != nil {
				return Report{}, err
			}
			path, dir, err := safePath(f.Name, l)
			if err != nil {
				return Report{}, err
			}
			mode := f.Mode()
			if dir && mode.Type() != os.ModeDir || !dir && !mode.IsRegular() {
				return Report{}, fmt.Errorf("%w: nonregular entry %q", ErrInvalid, f.Name)
			}
			// archive/zip maps unknown Unix type bits to a regular file.
			if f.CreatorVersion>>8 == 3 || f.CreatorVersion>>8 == 19 {
				kind := (f.ExternalAttrs >> 16) & 0xf000
				if kind != 0 && kind != 0x8000 && kind != 0x4000 {
					return Report{}, fmt.Errorf("%w: unknown Unix entry type", ErrInvalid)
				}
			}
			if f.Flags&0x2041 != 0 || f.Method != zip.Store && f.Method != zip.Deflate {
				return Report{}, fmt.Errorf("%w: encryption or compression method", ErrUnsupported)
			}
			if err := checkExtra(f.Extra); err != nil {
				return Report{}, err
			}
			if f.UncompressedSize64 > l.MaxFileBytes || f.UncompressedSize64 > l.MaxExpandedBytes-expanded {
				return Report{}, fmt.Errorf("%w: expanded bytes", ErrLimit)
			}
			if dir && (f.UncompressedSize64 != 0 || f.CompressedSize64 != 0 || f.CRC32 != 0) {
				return Report{}, fmt.Errorf("%w: nonempty directory", ErrInvalid)
			}
			if exceedsRatio(f.UncompressedSize64, f.CompressedSize64, l.MaxCompressionRatio) {
				return Report{}, fmt.Errorf("%w: compression ratio", ErrLimit)
			}
			offset, err := f.DataOffset()
			if err != nil || offset < 0 || offset > p.Size || f.CompressedSize64 > uint64(p.Size-offset) {
				return Report{}, fmt.Errorf("%w: payload bounds", ErrInvalid)
			}
			if err := registerPath(nodes, path, dir, &directoryCount, l.MaxDirectories); err != nil {
				return Report{}, err
			}
			expanded += f.UncompressedSize64
			// Even repeated directory records must have their streams verified.
			plan = append(plan, plannedEntry{f, path, p.Number, dir})
		}
		report.Parts = append(report.Parts, PartEvidence{p.Number, p.Name, p.Size, hash})
	}

	// No archive metadata validation below this point may initiate a new path.
	sort.Slice(plan, func(i, j int) bool {
		if plan[i].path == plan[j].path {
			return plan[i].part < plan[j].part
		}
		return plan[i].path < plan[j].path
	})
	made := make(map[string]bool)
	inventoried := make(map[string]bool)
	var actualTotal uint64
	for _, entry := range plan {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		components := strings.Split(entry.path, "/")
		dirs := components[:len(components)-1]
		if entry.dir {
			dirs = components
		}
		for i := range dirs {
			dir := strings.Join(dirs[:i+1], "/")
			if !made[dir] {
				if err := root.Mkdir(dir, 0o700); err != nil {
					return Report{}, err
				}
				made[dir] = true
			}
		}
		var output *os.File
		if !entry.dir {
			var err error
			output, err = root.OpenFile(entry.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return Report{}, err
			}
		}
		var writer io.Writer
		if output != nil {
			writer = output
		}
		sum, n, err := extractEntry(ctx, entry.file, writer, l.MaxExpandedBytes-actualTotal, l)
		if output != nil {
			closeErr := output.Close()
			if err == nil {
				err = closeErr
			}
		}
		if err != nil {
			return Report{}, fmt.Errorf("entry %q: %w", entry.path, err)
		}
		actualTotal += n
		if !inventoried[entry.path] {
			report.Entries = append(report.Entries, EntryEvidence{entry.path, entry.dir, entry.part, n, sum})
			inventoried[entry.path] = true
		}
	}
	for i, p := range parts {
		hash, err := hashPart(ctx, p)
		if err != nil {
			return Report{}, err
		}
		if hash != report.Parts[i].SHA256 {
			return Report{}, fmt.Errorf("%w: source changed during extraction", ErrInvalid)
		}
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	report.Complete = true
	report.ExpandedBytes = actualTotal
	data, err := json.Marshal(report)
	if err != nil {
		return Report{}, err
	}
	sum := sha256.Sum256(data)
	report.ManifestSHA256 = hex.EncodeToString(sum[:])
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

func pathKey(path string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(path)))
}

func safePath(name string, l Limits) (string, bool, error) {
	if name == "" || !utf8.ValidString(name) || len(name) > l.MaxPathBytes ||
		strings.ContainsAny(name, "\\\x00:") || strings.HasPrefix(name, "/") {
		return "", false, fmt.Errorf("%w: unsafe path %q", ErrInvalid, name)
	}
	dir := strings.HasSuffix(name, "/")
	path := strings.TrimSuffix(name, "/")
	components := strings.Split(path, "/")
	if len(components) > l.MaxDepth {
		return "", false, fmt.Errorf("%w: path depth", ErrLimit)
	}
	for _, component := range components {
		if component == "" || component == "." || component == ".." {
			return "", false, fmt.Errorf("%w: unsafe path %q", ErrInvalid, name)
		}
		if len(component) > l.MaxNameBytes {
			return "", false, fmt.Errorf("%w: path component length", ErrLimit)
		}
	}
	return path, dir, nil
}

func registerPath(nodes map[string]pathNode, path string, dir bool, directories *int, maxDirectories int) error {
	components := strings.Split(path, "/")
	for i := range components {
		prefix := strings.Join(components[:i+1], "/")
		key := pathKey(prefix)
		last := i == len(components)-1
		wantDir := !last || dir
		if old, ok := nodes[key]; ok {
			if old.path != prefix || old.dir != wantDir || last && !dir && old.explicit {
				return fmt.Errorf("%w: colliding path %q", ErrInvalid, path)
			}
			if last {
				old.explicit = true
				nodes[key] = old
			}
		} else {
			if wantDir {
				if *directories >= maxDirectories {
					return fmt.Errorf("%w: directory count", ErrLimit)
				}
				*directories += 1
			}
			nodes[key] = pathNode{prefix, wantDir, last}
		}
	}
	return nil
}

func checkDestination(root *os.Root) error {
	if root == nil {
		return ErrDestination
	}
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return ErrDestination
	}
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	if len(names) != 0 || !errors.Is(err, io.EOF) {
		return ErrDestination
	}
	return nil
}

type contextReaderAt struct {
	ctx context.Context
	r   io.ReaderAt
}

func (r contextReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.ReadAt(p, off)
	if e := r.ctx.Err(); e != nil {
		return n, e
	}
	if n < 0 || n > len(p) {
		return 0, fmt.Errorf("%w: invalid ReaderAt count", ErrInvalid)
	}
	if n == len(p) && errors.Is(err, io.EOF) {
		err = nil
	} else if n < len(p) && err == nil {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func hashPart(ctx context.Context, p Part) (string, error) {
	reader := contextReaderAt{ctx, p.Reader}
	var probe [1]byte
	n, err := reader.ReadAt(probe[:], p.Size)
	if n != 0 || !errors.Is(err, io.EOF) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: reader size mismatch", ErrParts)
	}
	hash := sha256.New()
	n64, err := io.CopyBuffer(hash, io.NewSectionReader(reader, 0, p.Size), make([]byte, 32<<10))
	if err != nil {
		return "", err
	}
	if n64 != p.Size {
		return "", fmt.Errorf("%w: reader size mismatch", ErrParts)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func exceedsRatio(expanded, compressed, ratio uint64) bool {
	if compressed == 0 {
		return expanded != 0
	}
	return expanded/compressed > ratio || expanded/compressed == ratio && expanded%compressed != 0
}

func extractEntry(ctx context.Context, f *zip.File, output io.Writer, remaining uint64, l Limits) (string, uint64, error) {
	if strings.HasSuffix(f.Name, "/") {
		// zip.File.Open otherwise skips directory CRC/descriptor verification.
		copy := *f
		copy.Name = strings.TrimSuffix(copy.Name, "/")
		f = &copy
	}
	r, err := f.Open()
	if err != nil {
		return "", 0, err
	}
	defer r.Close()
	h := sha256.New()
	var total uint64
	buf := make([]byte, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", total, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			size := uint64(n)
			if size > l.MaxFileBytes-total || size > remaining-total ||
				size > f.UncompressedSize64-total ||
				exceedsRatio(total+size, f.CompressedSize64, l.MaxCompressionRatio) {
				return "", total, ErrLimit
			}
			if err := ctx.Err(); err != nil {
				return "", total, err
			}
			h.Write(buf[:n])
			if output != nil {
				written, err := output.Write(buf[:n])
				if err != nil {
					return "", total, err
				}
				if written != n {
					return "", total, io.ErrShortWrite
				}
			}
			total += size
		}
		if readErr != nil {
			if readErr != io.EOF {
				return "", total, readErr
			}
			if total != f.UncompressedSize64 {
				return "", total, fmt.Errorf("%w: expanded size mismatch", ErrInvalid)
			}
			return hex.EncodeToString(h.Sum(nil)), total, nil
		}
		if n == 0 {
			return "", total, io.ErrNoProgress
		}
	}
}

func checkExtra(extra []byte) error {
	for len(extra) > 0 {
		if len(extra) < 4 {
			return fmt.Errorf("%w: malformed extra field", ErrInvalid)
		}
		id := binary.LittleEndian.Uint16(extra)
		n := int(binary.LittleEndian.Uint16(extra[2:]))
		if n > len(extra)-4 {
			return fmt.Errorf("%w: malformed extra field", ErrInvalid)
		}
		if id == 1 || id == 0x000d || id == 0x756e {
			return fmt.Errorf("%w: ZIP64 or link-bearing Unix extra field", ErrUnsupported)
		}
		extra = extra[4+n:]
	}
	return nil
}

// Bound central directory allocation before archive/zip eagerly reads it.
// Strict envelope checks also exclude split-disk and ambiguous appended ZIPs.
func checkZIP(r io.ReaderAt, size int64, maxEntries, maxName int, metadataRemaining *int64) (int, error) {
	var signature [4]byte
	if size >= 4 {
		if _, err := r.ReadAt(signature[:], 0); err != nil {
			return 0, err
		}
		magic := binary.LittleEndian.Uint32(signature[:])
		if magic != 0x04034b50 && magic != 0x06054b50 {
			return 0, fmt.Errorf("%w: not a ZIP", ErrUnsupported)
		}
	}
	if size < 22 {
		return 0, fmt.Errorf("%w: not a ZIP", ErrUnsupported)
	}
	tailSize := min(size, 22+65535)
	tail := make([]byte, int(tailSize))
	if _, err := r.ReadAt(tail, size-tailSize); err != nil {
		return 0, err
	}
	end := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:]) == 0x06054b50 {
			// archive/zip selects the last signature, including signatures
			// inside comments. Do not preflight a different end record.
			if i+22+int(binary.LittleEndian.Uint16(tail[i+20:])) != len(tail) {
				return 0, fmt.Errorf("%w: ambiguous ZIP end record", ErrInvalid)
			}
			end = i
			break
		}
	}
	if end < 0 {
		return 0, fmt.Errorf("%w: missing ZIP directory", ErrInvalid)
	}
	e := tail[end:]
	disk := binary.LittleEndian.Uint16(e[4:])
	directoryDisk := binary.LittleEndian.Uint16(e[6:])
	onDisk := binary.LittleEndian.Uint16(e[8:])
	count := binary.LittleEndian.Uint16(e[10:])
	length := uint64(binary.LittleEndian.Uint32(e[12:]))
	offset := uint64(binary.LittleEndian.Uint32(e[16:]))
	if count == math.MaxUint16 || length == math.MaxUint32 || offset == math.MaxUint32 {
		return 0, fmt.Errorf("%w: ZIP64", ErrUnsupported)
	}
	if disk != 0 || directoryDisk != 0 || onDisk != count {
		return 0, fmt.Errorf("%w: split-disk ZIP", ErrUnsupported)
	}
	if size < tailSize || end < 0 || *metadataRemaining < 0 {
		return 0, fmt.Errorf("%w: directory bounds", ErrInvalid)
	}
	endOffset := uint64(size-tailSize) + uint64(end)
	if offset > endOffset || length != endOffset-offset || endOffset > math.MaxInt64 {
		return 0, fmt.Errorf("%w: directory bounds", ErrInvalid)
	}
	if int(count) > maxEntries {
		return 0, fmt.Errorf("%w: entry count", ErrLimit)
	}
	if length > uint64(*metadataRemaining) {
		return 0, fmt.Errorf("%w: central directory metadata bytes", ErrLimit)
	}
	var header [46]byte
	position := offset
	for i := 0; i < int(count); i++ {
		if position > endOffset || endOffset-position < uint64(len(header)) {
			return 0, fmt.Errorf("%w: truncated central header", ErrInvalid)
		}
		if _, err := r.ReadAt(header[:], int64(position)); err != nil { //nolint:gosec // endOffset <= math.MaxInt64 verified above
			return 0, err
		}
		if binary.LittleEndian.Uint32(header[:]) != 0x02014b50 {
			return 0, fmt.Errorf("%w: central header signature", ErrInvalid)
		}
		name := int(binary.LittleEndian.Uint16(header[28:]))
		extra := uint64(binary.LittleEndian.Uint16(header[30:]))
		comment := uint64(binary.LittleEndian.Uint16(header[32:]))
		if name > maxName {
			return 0, fmt.Errorf("%w: path length", ErrLimit)
		}
		if binary.LittleEndian.Uint16(header[34:]) != 0 {
			return 0, fmt.Errorf("%w: split-disk entry", ErrUnsupported)
		}
		position += 46
		if uint64(name)+extra+comment > endOffset-position {
			return 0, fmt.Errorf("%w: central header bounds", ErrInvalid)
		}
		if err := checkLocal(r, header[:], position, offset); err != nil {
			return 0, err
		}
		position += uint64(name) + extra + comment
	}
	if position != endOffset {
		return 0, fmt.Errorf("%w: directory count mismatch", ErrInvalid)
	}
	*metadataRemaining -= int64(length) //nolint:gosec // length <= uint64(*metadataRemaining) verified above
	return int(count), nil
}

// Local names are never used as output paths, but rejecting inconsistent or
// link-bearing local metadata avoids accepting ambiguous archive inventories.
func checkLocal(r io.ReaderAt, central []byte, centralNameOffset, directoryOffset uint64) error {
	localOffset := uint64(binary.LittleEndian.Uint32(central[42:]))
	if localOffset == math.MaxUint32 {
		return fmt.Errorf("%w: ZIP64 local offset", ErrUnsupported)
	}
	if localOffset > directoryOffset || directoryOffset-localOffset < 30 {
		return fmt.Errorf("%w: local header bounds", ErrInvalid)
	}
	var local [30]byte
	if _, err := r.ReadAt(local[:], int64(localOffset)); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(local[:]) != 0x04034b50 ||
		binary.LittleEndian.Uint16(local[6:]) != binary.LittleEndian.Uint16(central[8:]) ||
		binary.LittleEndian.Uint16(local[8:]) != binary.LittleEndian.Uint16(central[10:]) {
		return fmt.Errorf("%w: inconsistent local header", ErrInvalid)
	}
	nameLen := int(binary.LittleEndian.Uint16(local[26:]))
	extraLen := int(binary.LittleEndian.Uint16(local[28:]))
	bodyOffset := localOffset + 30
	if nameLen != int(binary.LittleEndian.Uint16(central[28:])) ||
		uint64(nameLen+extraLen) > directoryOffset-bodyOffset {
		return fmt.Errorf("%w: local name or extra bounds", ErrInvalid)
	}
	localData := make([]byte, nameLen+extraLen)
	if _, err := r.ReadAt(localData, int64(bodyOffset)); err != nil {
		return err
	}
	centralName := make([]byte, nameLen)
	if _, err := r.ReadAt(centralName, int64(centralNameOffset)); err != nil { //nolint:gosec // centralNameOffset <= endOffset <= math.MaxInt64
		return err
	}
	if string(localData[:nameLen]) != string(centralName) {
		return fmt.Errorf("%w: inconsistent local name", ErrInvalid)
	}
	if err := checkExtra(localData[nameLen:]); err != nil {
		return err
	}
	bodyOffset += uint64(nameLen + extraLen)
	compressed := binary.LittleEndian.Uint32(central[20:])
	expanded := binary.LittleEndian.Uint32(central[24:])
	if compressed == math.MaxUint32 || expanded == math.MaxUint32 {
		return fmt.Errorf("%w: ZIP64 entry size", ErrUnsupported)
	}
	if uint64(compressed) > directoryOffset-bodyOffset {
		return fmt.Errorf("%w: local payload bounds", ErrInvalid)
	}
	// Without a data descriptor, all local size and CRC fields are authoritative.
	if binary.LittleEndian.Uint16(local[6:])&8 == 0 &&
		(binary.LittleEndian.Uint32(local[14:]) != binary.LittleEndian.Uint32(central[16:]) ||
			binary.LittleEndian.Uint32(local[18:]) != compressed ||
			binary.LittleEndian.Uint32(local[22:]) != expanded) {
		return fmt.Errorf("%w: inconsistent local size or CRC", ErrInvalid)
	}
	return nil
}
