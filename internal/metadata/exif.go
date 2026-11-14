package metadata

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	exif "github.com/dsoprea/go-exif/v3"
	exifcommon "github.com/dsoprea/go-exif/v3/common"
	exifundefined "github.com/dsoprea/go-exif/v3/undefined"
)

const (
	GoExifModule  = "github.com/dsoprea/go-exif/v3"
	GoExifVersion = "v3.0.1"
	maxOutput     = 2 << 20
	maxTagBytes   = 256 << 10
)

type Result struct {
	Source      string                     `json:"source"`
	Tool        string                     `json:"tool"`
	ToolVersion string                     `json:"toolVersion"`
	Present     bool                       `json:"exifPresent"`
	Orientation int                        `json:"orientation"`
	Assumed     bool                       `json:"orientationAssumed"`
	Tags        map[string]json.RawMessage `json:"tags"`
	Warnings    []string                   `json:"warnings"`
}

type Reader struct {
	Timeout      time.Duration
	MaxReadBytes int64
}

func (r Reader) Read(ctx context.Context, path string) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return Result{}, err
	}
	file, err := os.Open(absolute)
	if err != nil {
		return Result{}, fmt.Errorf("metadata source: %w", err)
	}
	defer file.Close()
	return r.ReadFile(ctx, file)
}

// ReadFile shares the decoder's open source, even if its pathname is renamed.
func (r Reader) ReadFile(ctx context.Context, file *os.File) (Result, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	readBytes := r.MaxReadBytes
	if readBytes == 0 {
		readBytes = 32 << 20
	}
	if timeout <= 0 || timeout > time.Minute || readBytes < 1 || readBytes > 32<<20 {
		return Result{}, fmt.Errorf("invalid EXIF timeout or read budget")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 512<<20 {
		return Result{}, fmt.Errorf("metadata source must be a non-empty regular file <=512 MiB")
	}
	input := &boundedInput{ctx: ctx, input: file, remaining: readBytes}
	result, err := extractContext(ctx, input, info.Size())
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if input.failure != nil {
		return Result{}, input.failure
	}
	if err != nil {
		return Result{}, fmt.Errorf("go-exif extraction: %w", err)
	}
	if keywords, err := jpegKeywords(ctx, input, info.Size()); err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		result.Warnings = append(result.Warnings, "JPEG XMP keywords require review: "+err.Error())
	} else if keywords != nil {
		result.Tags["XMP:Subject"] = keywords
	}
	after, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	if !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return Result{}, fmt.Errorf("metadata source changed during extraction")
	}
	result.Source = file.Name()
	data, err := json.Marshal(result)
	if err != nil {
		return Result{}, err
	}
	if len(data) >= maxOutput {
		return Result{}, fmt.Errorf("go-exif metadata exceeds 2 MiB output limit")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return result, nil
}

func extractContext(ctx context.Context, input io.ReaderAt, size int64) (Result, error) {
	result := Result{
		Tool: GoExifModule, ToolVersion: GoExifVersion, Orientation: 1, Assumed: true,
		Tags:     map[string]json.RawMessage{},
		Warnings: []string{"IPTC, non-keyword XMP and vendor MakerNotes are not decoded; unknown tags may be omitted"},
	}
	source, found, err := exifSource(input, size)
	if err != nil {
		return Result{}, err
	}
	if !found {
		result.Warnings = append(result.Warnings, "no EXIF block; orientation is assumed identity")
		return result, nil
	}
	var header [8]byte
	if _, err := source.ReadAt(header[:], 0); err != nil {
		return Result{}, fmt.Errorf("read EXIF header: %w", err)
	}
	// ORF's IFD offsets are TIFF-relative; normalize only the private header copy.
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return Result{}, fmt.Errorf("invalid EXIF byte order")
	}
	switch order.Uint16(header[2:4]) {
	case 42:
	case 0x4f52, 0x5352:
		order.PutUint16(header[2:4], 42)
	default:
		return Result{}, fmt.Errorf("unsupported TIFF/ORF EXIF signature")
	}
	eh, err := exif.ParseExifHeader(header[:])
	if err != nil {
		return Result{}, fmt.Errorf("parse EXIF header: %w", err)
	}
	if eh.FirstIfdOffset < 8 || int64(eh.FirstIfdOffset)+6 > source.Size() {
		return Result{}, fmt.Errorf("EXIF first IFD offset is outside metadata")
	}
	if err := validateRootOrientation(source, eh); err != nil {
		return Result{}, err
	}
	mapping, err := exifcommon.NewIfdMappingWithStandard()
	if err != nil {
		return Result{}, err
	}
	index := exif.NewTagIndex()
	index.SetUniversalSearch(true)
	enumerator := exif.NewIfdEnumerate(mapping, index, exif.NewExifReadSeeker(source), eh.ByteOrder)
	tagCount, encodedBytes := 0, 0
	visitor := func(entry *exif.IfdTagEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		tagCount++
		if tagCount > 4096 {
			return fmt.Errorf("EXIF exceeds 4096 tag limit")
		}
		path := entry.IfdPath()
		if path == "IFD" || strings.HasPrefix(path, "IFD/") {
			path = "IFD0" + strings.TrimPrefix(path, "IFD")
		}
		name := entry.TagName()
		if name == "" {
			name = fmt.Sprintf("0x%04x", entry.TagId())
		}
		key := path + ":" + name
		if entry.TagType() == exifcommon.TypeUndefined && entry.TagId() == 0x927c {
			result.Warnings = append(result.Warnings, "opaque EXIF tag not decoded: "+key)
			return nil
		}
		unitSize := 1
		if entry.TagType() != exifcommon.TypeUndefined {
			unitSize = entry.TagType().Size()
		}
		if uint64(entry.UnitCount())*uint64(unitSize) > maxTagBytes {
			return fmt.Errorf("EXIF %s exceeds 256 KiB value limit", key)
		}
		value, err := entry.Value()
		if errors.Is(err, exifcommon.ErrUnhandledUndefinedTypedTag) || errors.Is(err, exifundefined.ErrUnparseableValue) {
			result.Warnings = append(result.Warnings, "opaque EXIF tag not decoded: "+key)
			return nil
		}
		if err != nil {
			return fmt.Errorf("read EXIF %s: %w", key, err)
		}
		// go-exif loads TIFF thumbnails after visiting the length tag.
		if entry.IsThumbnailSize() {
			lengths, ok := value.([]uint32)
			if !ok || len(lengths) != 1 || lengths[0] > 16<<20 {
				return fmt.Errorf("invalid or over-budget EXIF thumbnail length")
			}
		}
		if path == "IFD0" && entry.TagId() == 0x0112 {
			values, ok := value.([]uint16)
			if !ok || len(values) != 1 || values[0] < 1 || values[0] > 8 {
				return fmt.Errorf("invalid EXIF orientation")
			}
			orientation := int(values[0])
			if !result.Assumed && result.Orientation != orientation {
				return fmt.Errorf("conflicting EXIF orientations")
			}
			result.Orientation, result.Assumed = orientation, false
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode EXIF %s: %w", key, err)
		}
		encodedBytes += len(encoded) + len(key)
		if encodedBytes > 1<<20 {
			return fmt.Errorf("EXIF values exceed 1 MiB metadata budget")
		}
		base := key
		for copy := 2; result.Tags[key] != nil; copy++ {
			key = fmt.Sprintf("%s#%d", base, copy)
		}
		result.Tags[key] = encoded
		return nil
	}
	if _, err := enumerator.Scan(exifcommon.IfdStandardIfdIdentity, eh.FirstIfdOffset, visitor, nil); err != nil {
		return Result{}, fmt.Errorf("parse EXIF IFDs: %w", err)
	}
	result.Present = true
	return result, nil
}

// go-exif skips invalid tag types; a broken main orientation must not become identity.
func validateRootOrientation(source *io.SectionReader, header exif.ExifHeader) error {
	var countBytes [2]byte
	if _, err := source.ReadAt(countBytes[:], int64(header.FirstIfdOffset)); err != nil {
		return err
	}
	count := int(header.ByteOrder.Uint16(countBytes[:]))
	if count > 4096 {
		return fmt.Errorf("EXIF root exceeds 4096 tag limit")
	}
	for i := 0; i < count; i++ {
		var entry [12]byte
		if _, err := source.ReadAt(entry[:], int64(header.FirstIfdOffset)+2+int64(i)*12); err != nil {
			return fmt.Errorf("read EXIF root entry: %w", err)
		}
		if header.ByteOrder.Uint16(entry[:2]) == 0x0112 &&
			(header.ByteOrder.Uint16(entry[2:4]) != 3 || header.ByteOrder.Uint32(entry[4:8]) != 1) {
			return fmt.Errorf("invalid EXIF orientation type or count")
		}
	}
	return nil
}

func exifSource(file io.ReaderAt, size int64) (*io.SectionReader, bool, error) {
	var magic [2]byte
	if _, err := file.ReadAt(magic[:], 0); err != nil {
		return nil, false, fmt.Errorf("read metadata container: %w", err)
	}
	if magic == [2]byte{0x89, 'P'} {
		return pngExif(file, size)
	}
	if magic != [2]byte{0xff, 0xd8} {
		if string(magic[:]) != "II" && string(magic[:]) != "MM" {
			return nil, false, fmt.Errorf("unsupported metadata container: expected JPEG, PNG, TIFF or Olympus ORF")
		}
		return io.NewSectionReader(file, 0, size), true, nil
	}
	source := io.NewSectionReader(file, 2, size-2)
	for range 4096 {
		var marker [2]byte
		if _, err := io.ReadFull(source, marker[:]); err != nil {
			return nil, false, fmt.Errorf("read JPEG metadata marker: %w", err)
		}
		if marker[0] != 0xff {
			return nil, false, fmt.Errorf("invalid JPEG metadata marker")
		}
		for marker[1] == 0xff {
			if _, err := io.ReadFull(source, marker[1:]); err != nil {
				return nil, false, err
			}
		}
		if marker[1] == 0xda || marker[1] == 0xd9 {
			return nil, false, nil
		}
		if marker[1] == 0x01 || (marker[1] >= 0xd0 && marker[1] <= 0xd7) {
			continue
		}
		var lengthBytes [2]byte
		if _, err := io.ReadFull(source, lengthBytes[:]); err != nil {
			return nil, false, err
		}
		length := int64(binary.BigEndian.Uint16(lengthBytes[:])) - 2
		position, err := source.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, false, err
		}
		if length < 0 || position+length > source.Size() {
			return nil, false, fmt.Errorf("JPEG metadata segment exceeds source")
		}
		if marker[1] == 0xe1 && length >= 6 {
			var prefix [6]byte
			if _, err := source.ReadAt(prefix[:], position); err != nil {
				return nil, false, err
			}
			if string(prefix[:]) == "Exif\x00\x00" {
				return io.NewSectionReader(file, 2+position+6, length-6), true, nil
			}
		}
		if _, err := source.Seek(length, io.SeekCurrent); err != nil {
			return nil, false, err
		}
	}
	return nil, false, fmt.Errorf("JPEG metadata exceeds 4096 segment limit")
}
