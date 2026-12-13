// Package orientation rewrites primary orientation metadata without decoding
// pixels or relocating existing metadata. It is not a file replacement or backup
// mechanism: callers must stage output separately from the immutable input and
// discard partial output on any error.
package orientation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	// ErrUnsupported identifies formats or layouts that cannot be safely edited.
	ErrUnsupported = errors.New("orientation: unsupported format or layout")
	// ErrLimit identifies inputs exceeding the 512 MiB size or parser work limit.
	ErrLimit = errors.New("orientation: limit exceeded")
)

const maxSize int64 = 512 << 20

// Report describes a successful rewrite. Hashes are lowercase hexadecimal
// SHA-256 digests of the entire input and output. Before is 1 when JPEG EXIF was
// absent (the implicit untransformed orientation).
type Report struct {
	InputHash, OutputHash   string
	InputBytes, OutputBytes int64
	Before, After           int
}

type edit struct {
	offset int64
	remove int64
	value  []byte
	before int
}

// Rewrite writes a deterministic orientation value (1..8) to output. Supported
// formats are exactly "jpeg", "jpg", and "orf". Input must remain unchanged
// throughout the call and output must not alias it. Neither stream is closed.
//
// ORF accepts classic TIFF (42) and Olympus (0x4f52, 0x5352) headers with
// either byte order, and requires one valid inline IFD0 SHORT/count-1 orientation.
// JPEG patches the same EXIF field, or inserts minimal EXIF immediately after
// SOI when EXIF is absent. Existing EXIF without orientation is refused rather
// than moving proprietary metadata. Standard XMP APP1 is preserved only when
// bounded XML validation finds no Orientation element or attribute, regardless
// of namespace. Extended XMP, other non-EXIF APP1, Photoshop APP13 packets (which
// can carry XMP), and TIFF XMP tags are conservatively refused so conflicting
// orientation cannot silently survive. Multi-picture JPEG (MPF) is refused.
// JPEG supports baseline, extended sequential, and progressive Huffman layouts;
// trailers and ambiguous marker layouts are refused. Metadata and compressed
// pixels are never reencoded.
//
// Validation precedes writing, but I/O errors or cancellation during streaming
// may leave partial output. A nonzero report is returned only on success.
// Memory is bounded independently of source size (at most one classic IFD).
func Rewrite(ctx context.Context, input io.ReaderAt, size int64, output io.Writer, format string, target int) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if size > maxSize {
		return Report{}, ErrLimit
	}
	if size < 0 || target < 1 || target > 8 || input == nil || output == nil {
		return Report{}, errors.New("orientation: invalid argument")
	}
	source := checkedInput{ctx, input}
	var change edit
	var err error
	switch format {
	case "jpeg", "jpg":
		change, err = jpegEdit(ctx, source, size, target)
	case "orf":
		change, err = tiffEdit(source, size, true, target)
	default:
		err = ErrUnsupported
	}
	if err != nil {
		return Report{}, err
	}
	inHash, outHash := sha256.New(), sha256.New()
	reader := io.TeeReader(io.NewSectionReader(source, 0, size), inHash)
	writer := contextWriter{ctx, io.MultiWriter(output, outHash)}
	buffer := make([]byte, 64<<10)
	copyPart := func(n int64, dst io.Writer) error {
		written, err := io.CopyBuffer(dst, io.LimitReader(reader, n), buffer)
		if err == nil && written != n {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	if err = copyPart(change.offset, writer); err == nil {
		err = copyPart(change.remove, io.Discard)
	}
	if err == nil {
		_, err = writer.Write(change.value)
	}
	if err == nil {
		err = copyPart(size-change.offset-change.remove, writer)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return Report{}, err
	}
	return Report{
		InputHash: hex.EncodeToString(inHash.Sum(nil)), OutputHash: hex.EncodeToString(outHash.Sum(nil)),
		InputBytes: size, OutputBytes: size - change.remove + int64(len(change.value)),
		Before: change.before, After: target,
	}, nil
}

type checkedInput struct {
	ctx context.Context
	io.ReaderAt
}

func (r checkedInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.ReaderAt.ReadAt(p, off)
	if n < 0 || n > len(p) {
		return 0, errors.New("orientation: invalid reader count")
	}
	if n != len(p) && err == nil {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

type contextWriter struct {
	ctx context.Context
	io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.Writer.Write(p)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func unsafeLayout(reason string) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, reason)
}

func readAt(r io.ReaderAt, size, off int64, p []byte) error {
	if off < 0 || off > size || int64(len(p)) > size-off {
		return unsafeLayout("metadata outside source")
	}
	_, err := r.ReadAt(p, off)
	return err
}

func tiffEdit(r io.ReaderAt, size int64, orf bool, target int) (edit, error) {
	var header [8]byte
	if err := readAt(r, size, 0, header[:]); err != nil {
		return edit{}, err
	}
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return edit{}, unsafeLayout("invalid TIFF byte order")
	}
	magic := order.Uint16(header[2:4])
	if magic != 42 && !(orf && (magic == 0x4f52 || magic == 0x5352)) {
		return edit{}, unsafeLayout("invalid TIFF magic")
	}
	offset := int64(order.Uint32(header[4:]))
	if offset < 8 || offset%2 != 0 {
		return edit{}, unsafeLayout("invalid primary IFD offset")
	}
	var countBytes [2]byte
	if err := readAt(r, size, offset, countBytes[:]); err != nil {
		return edit{}, err
	}
	count := int(order.Uint16(countBytes[:]))
	end := offset + 2 + int64(count*12+4)
	if end > size {
		return edit{}, unsafeLayout("truncated primary IFD")
	}
	pending := []int64{offset}
	seen := make(map[int64]bool)
	entries := 0
	numberBudget := 65536
	var result edit
	found := false
	for len(pending) > 0 {
		directory := pending[0]
		pending = pending[1:]
		if len(seen) >= 4096 {
			return edit{}, ErrLimit
		}
		if seen[directory] {
			return edit{}, unsafeLayout("cyclic or shared TIFF directory")
		}
		seen[directory] = true
		if err := readAt(r, size, directory, countBytes[:]); err != nil {
			return edit{}, err
		}
		count = int(order.Uint16(countBytes[:]))
		entries += count
		if entries > 65536 {
			return edit{}, ErrLimit
		}
		table := make([]byte, count*12+4)
		if directory != offset && directory < end && directory+2+int64(len(table)) > offset {
			return edit{}, unsafeLayout("overlapping TIFF directory")
		}
		if err := readAt(r, size, directory+2, table); err != nil {
			return edit{}, err
		}
		addDirectory := func(ptr int64) error {
			if ptr < 8 || ptr > size-2 || ptr%2 != 0 || ptr >= offset && ptr < end {
				return unsafeLayout("unsafe directory pointer")
			}
			if len(pending) >= 4096 {
				return ErrLimit
			}
			pending = append(pending, ptr)
			return nil
		}
		dataFields := make(map[uint16][]uint32)
		for i := 0; i < count; i++ {
			entry := table[i*12 : i*12+12]
			tag := order.Uint16(entry)
			typ := order.Uint16(entry[2:])
			n := uint64(order.Uint32(entry[4:]))
			// Classic TIFF field widths. Unknown types cannot be range-checked.
			widths := [...]uint64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8, 4}
			if int(typ) >= len(widths) || typ == 0 || n == 0 {
				return edit{}, unsafeLayout("invalid TIFF field type or count")
			}
			length := n * widths[typ]
			if length > 4 {
				start := int64(order.Uint32(entry[8:]))
				if start < 8 || start > size || length > uint64(size-start) ||
					(start < end && start+int64(length) > offset) {
					return edit{}, unsafeLayout("out-of-bounds or overlapping TIFF value")
				}
			}
			if tag == 700 {
				return edit{}, unsafeLayout("XMP metadata requires reconciliation")
			}
			// Directory pointers must not alias the header or primary table.
			if tag == 0x8769 || tag == 0x8825 || tag == 0x014a || tag == 0xa005 || typ == 13 {
				if typ != 4 && typ != 13 || n != 1 && tag != 0x014a && typ != 13 {
					return edit{}, unsafeLayout("unsupported directory pointer")
				}
				pointers, err := tiffNumbers(r, size, order, entry, &numberBudget)
				if err != nil {
					return edit{}, err
				}
				for _, ptr := range pointers {
					if err := addDirectory(int64(ptr)); err != nil {
						return edit{}, err
					}
				}
			}
			switch tag {
			case 0x111, 0x117, 0x144, 0x145, 0x201, 0x202:
				if _, exists := dataFields[tag]; exists {
					return edit{}, unsafeLayout("duplicate image data field")
				}
				values, err := tiffNumbers(r, size, order, entry, &numberBudget)
				if err != nil {
					return edit{}, err
				}
				dataFields[tag] = values
			}
			if tag != 0x0112 || directory != offset {
				continue
			}
			if found || typ != 3 || n != 1 {
				return edit{}, unsafeLayout("duplicate or invalid orientation")
			}
			before := int(order.Uint16(entry[8:]))
			if before < 1 || before > 8 {
				return edit{}, unsafeLayout("orientation outside 1..8")
			}
			value := make([]byte, 2)
			order.PutUint16(value, uint16(target))
			result = edit{directory + 2 + int64(i*12) + 8, 2, value, before}
			found = true
		}
		for _, pair := range [][2]uint16{{0x111, 0x117}, {0x144, 0x145}, {0x201, 0x202}} {
			offsets, lengths := dataFields[pair[0]], dataFields[pair[1]]
			if len(offsets) != len(lengths) {
				return edit{}, unsafeLayout("unpaired image data offsets")
			}
			for i, off := range offsets {
				start, length := int64(off), int64(lengths[i])
				if start < 8 || length == 0 || start > size || length > size-start ||
					start < end && start+length > offset {
					return edit{}, unsafeLayout("out-of-bounds or overlapping image data")
				}
			}
		}
		next := int64(order.Uint32(table[count*12:]))
		if next != 0 {
			if err := addDirectory(next); err != nil {
				return edit{}, err
			}
		}
	}
	if !found {
		return edit{}, unsafeLayout("missing primary orientation")
	}
	return result, nil
}

func tiffNumbers(r io.ReaderAt, size int64, order binary.ByteOrder, entry []byte, budget *int) ([]uint32, error) {
	typ, count := order.Uint16(entry[2:]), order.Uint32(entry[4:])
	if typ != 3 && typ != 4 && typ != 13 {
		return nil, unsafeLayout("invalid offset or length type")
	}
	if uint64(count) > uint64(*budget) {
		return nil, ErrLimit
	}
	*budget -= int(count)
	width := 4
	if typ == 3 {
		width = 2
	}
	data := entry[8:12]
	if int(count)*width > 4 {
		data = make([]byte, int(count)*width)
		if err := readAt(r, size, int64(order.Uint32(entry[8:])), data); err != nil {
			return nil, err
		}
	}
	numbers := make([]uint32, count)
	for i := range numbers {
		if width == 2 {
			numbers[i] = uint32(order.Uint16(data[i*width:]))
		} else {
			numbers[i] = order.Uint32(data[i*width:])
		}
	}
	return numbers, nil
}

func minimalEXIF(target int) []byte {
	data := []byte{
		0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0,
		'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0,
		0x12, 1, 3, 0, 1, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0,
	}
	data[28] = byte(target)
	return data
}

func jpegEdit(ctx context.Context, r io.ReaderAt, size int64, target int) (edit, error) {
	reader := bufio.NewReaderSize(io.NewSectionReader(r, 0, size), 64<<10)
	position := int64(0)
	readByte := func() (byte, error) {
		b, err := reader.ReadByte()
		if err == nil {
			position++
		}
		return b, err
	}
	first, err := readByte()
	if err != nil {
		return edit{}, err
	}
	second, err := readByte()
	if err != nil {
		return edit{}, err
	}
	if first != 0xff || second != 0xd8 {
		return edit{}, unsafeLayout("missing JPEG SOI")
	}
	change := edit{offset: 2, value: minimalEXIF(target), before: 1}
	exif, frame, scan, entropy := false, false, false, false
	for markers := 0; ; {
		if err := ctx.Err(); err != nil {
			return edit{}, err
		}
		if markers >= 65536 {
			return edit{}, ErrLimit
		}
		b, err := readByte()
		if err != nil {
			return edit{}, err
		}
		if entropy {
			for b != 0xff {
				b, err = readByte()
				if err != nil {
					return edit{}, err
				}
			}
		} else if b != 0xff {
			return edit{}, unsafeLayout("data outside JPEG scan")
		}
		marker, err := readByte()
		if err != nil {
			return edit{}, err
		}
		filled := false
		for marker == 0xff {
			filled = true
			marker, err = readByte()
			if err != nil {
				return edit{}, err
			}
		}
		if entropy && (marker == 0 || marker >= 0xd0 && marker <= 0xd7) {
			if marker == 0 && filled {
				return edit{}, unsafeLayout("ambiguous JPEG byte stuffing")
			}
			continue
		}
		markers++
		entropy = false
		if marker == 0xd9 {
			if !scan || position != size {
				return edit{}, unsafeLayout("missing scan or JPEG trailer")
			}
			return change, nil
		}
		if !(marker >= 0xe0 && marker <= 0xef || marker == 0xfe ||
			marker == 0xc0 || marker == 0xc1 || marker == 0xc2 ||
			marker == 0xc4 || marker == 0xdb || marker == 0xdd || marker == 0xda) {
			return edit{}, unsafeLayout("unsupported JPEG marker")
		}
		var lengthBytes [2]byte
		if _, err := io.ReadFull(reader, lengthBytes[:]); err != nil {
			return edit{}, err
		}
		position += 2
		length := int(binary.BigEndian.Uint16(lengthBytes[:])) - 2
		if length < 0 || int64(length) > size-position {
			return edit{}, unsafeLayout("invalid JPEG segment length")
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(reader, payload); err != nil {
			return edit{}, err
		}
		payloadOffset := position
		position += int64(length)
		switch marker {
		case 0xe1:
			if scan {
				return edit{}, unsafeLayout("APP1 after JPEG scan")
			}
			const xmpHeader = "http://ns.adobe.com/xap/1.0/\x00"
			if bytes.HasPrefix(payload, []byte(xmpHeader)) {
				if err := validateXMP(ctx, payload[len(xmpHeader):]); err != nil {
					return edit{}, err
				}
				continue
			}
			if !bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
				return edit{}, unsafeLayout("unsupported APP1 (including extended XMP)")
			}
			if exif {
				return edit{}, unsafeLayout("multiple EXIF segments")
			}
			exif = true
			change, err = tiffEdit(bytes.NewReader(payload[6:]), int64(len(payload)-6), false, target)
			if err != nil {
				return edit{}, err
			}
			change.offset += payloadOffset + 6
		case 0xe2:
			if bytes.HasPrefix(payload, []byte("MPF\x00")) {
				return edit{}, unsafeLayout("multi-picture JPEG")
			}
		case 0xed:
			return edit{}, unsafeLayout("Photoshop APP13 may contain XMP")
		case 0xc0, 0xc1, 0xc2:
			if frame || scan || len(payload) < 6 || payload[5] == 0 || len(payload) != 6+3*int(payload[5]) ||
				binary.BigEndian.Uint16(payload[1:]) == 0 || binary.BigEndian.Uint16(payload[3:]) == 0 ||
				(payload[0] != 8 && payload[0] != 12) || marker == 0xc0 && payload[0] != 8 {
				return edit{}, unsafeLayout("ambiguous JPEG frame")
			}
			frame = true
		case 0xda:
			if !frame || len(payload) < 4 || payload[0] == 0 || len(payload) != 4+2*int(payload[0]) {
				return edit{}, unsafeLayout("invalid JPEG scan")
			}
			scan, entropy = true, true
		case 0xdd:
			if len(payload) != 2 {
				return edit{}, unsafeLayout("invalid JPEG restart interval")
			}
		case 0xc4, 0xdb:
			if len(payload) == 0 {
				return edit{}, unsafeLayout("empty JPEG coding table")
			}
		}
	}
}

// RawToken permits checking namespace declarations explicitly: encoding/xml's
// Token accepts undeclared prefixes, which must not make malformed XMP safe.
func validateXMP(ctx context.Context, packet []byte) error {
	const xmlNamespace = "http://www.w3.org/XML/1998/namespace"
	packet = bytes.TrimPrefix(packet, []byte{0xef, 0xbb, 0xbf})
	type binding struct {
		prefix, previous string
		existed          bool
	}
	type element struct {
		name     xml.Name
		bindings []binding
	}
	namespaces := map[string]string{"xml": xmlNamespace}
	var stack []element
	roots := 0
	decoder := xml.NewDecoder(bytes.NewReader(packet))
	resolve := func(name xml.Name, attribute bool) (xml.Name, error) {
		if strings.Contains(name.Local, ":") || strings.Contains(name.Space, ":") || name.Space == "xmlns" {
			return xml.Name{}, unsafeLayout("invalid XMP namespace name")
		}
		if name.Space == "" && attribute {
			return name, nil
		}
		namespace, exists := namespaces[name.Space]
		if name.Space != "" && !exists {
			return xml.Name{}, unsafeLayout("undeclared XMP namespace")
		}
		return xml.Name{Space: namespace, Local: name.Local}, nil
	}
	for tokens := 0; ; tokens++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tokens >= 16384 {
			return ErrLimit
		}
		token, err := decoder.RawToken()
		if errors.Is(err, io.EOF) {
			if roots != 1 || len(stack) != 0 {
				return unsafeLayout("missing or incomplete XMP root")
			}
			return nil
		}
		if err != nil {
			return unsafeLayout("malformed XMP XML: " + err.Error())
		}
		switch token := token.(type) {
		case xml.StartElement:
			if len(stack) >= 64 {
				return ErrLimit
			}
			if len(stack) == 0 {
				roots++
				if roots != 1 {
					return unsafeLayout("multiple XMP roots")
				}
			}
			current := element{name: token.Name}
			rawAttributes := make(map[xml.Name]bool)
			for _, attribute := range token.Attr {
				if rawAttributes[attribute.Name] {
					return unsafeLayout("duplicate XMP attribute")
				}
				rawAttributes[attribute.Name] = true
				if attribute.Name.Local == "Orientation" || attribute.Name.Local == "HasExtendedXMP" {
					return unsafeLayout("XMP orientation or extended packet requires reconciliation")
				}
				prefix := attribute.Name.Local
				if attribute.Name.Space == "" && prefix == "xmlns" {
					prefix = ""
				} else if attribute.Name.Space != "xmlns" {
					continue
				}
				if prefix == "xmlns" || prefix != "" && attribute.Value == "" ||
					(prefix == "xml") != (attribute.Value == xmlNamespace) ||
					attribute.Value == "http://www.w3.org/2000/xmlns/" {
					return unsafeLayout("invalid XMP namespace declaration")
				}
				previous, existed := namespaces[prefix]
				current.bindings = append(current.bindings, binding{prefix, previous, existed})
				namespaces[prefix] = attribute.Value
			}
			if token.Name.Local == "Orientation" || token.Name.Local == "HasExtendedXMP" {
				return unsafeLayout("XMP orientation or extended packet requires reconciliation")
			}
			if _, err := resolve(token.Name, false); err != nil {
				return err
			}
			expandedAttributes := make(map[xml.Name]bool)
			for _, attribute := range token.Attr {
				if attribute.Name.Space == "xmlns" || attribute.Name == (xml.Name{Local: "xmlns"}) {
					continue
				}
				name, err := resolve(attribute.Name, true)
				if err != nil {
					return err
				}
				if expandedAttributes[name] {
					return unsafeLayout("duplicate expanded XMP attribute")
				}
				expandedAttributes[name] = true
			}
			stack = append(stack, current)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].name != token.Name {
				return unsafeLayout("mismatched XMP element")
			}
			for _, binding := range stack[len(stack)-1].bindings {
				if binding.existed {
					namespaces[binding.prefix] = binding.previous
				} else {
					delete(namespaces, binding.prefix)
				}
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 && len(bytes.Trim(token, " \t\r\n")) != 0 {
				return unsafeLayout("text outside XMP root")
			}
		case xml.Directive:
			return unsafeLayout("XMP XML directives are unsupported")
		case xml.ProcInst:
			if strings.EqualFold(token.Target, "xml") && (token.Target != "xml" || tokens != 0) {
				return unsafeLayout("misplaced XMP XML declaration")
			}
		}
	}
}
