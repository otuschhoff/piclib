package metasync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"reflect"
	"testing"
)

func segment(marker byte, payload []byte) []byte {
	out := []byte{0xff, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(out, payload...)
}

func xmpSegment(b []byte) []byte { return segment(0xe1, append(bytes.Clone(standardXMP), b...)) }

func exifPayload() []byte {
	// Valid little-endian TIFF, IFD0 orientation=6, opaque EXIF MakerNote.
	tiff := make([]byte, 56)
	copy(tiff, []byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	binary.LittleEndian.PutUint16(tiff[8:], 2)
	binary.LittleEndian.PutUint16(tiff[10:], 0x112)
	binary.LittleEndian.PutUint16(tiff[12:], 3)
	binary.LittleEndian.PutUint32(tiff[14:], 1)
	binary.LittleEndian.PutUint16(tiff[18:], 6)
	binary.LittleEndian.PutUint16(tiff[22:], 0x8769)
	binary.LittleEndian.PutUint16(tiff[24:], 4)
	binary.LittleEndian.PutUint32(tiff[26:], 1)
	binary.LittleEndian.PutUint32(tiff[30:], 38)
	binary.LittleEndian.PutUint16(tiff[38:], 1)
	binary.LittleEndian.PutUint16(tiff[40:], 0x927c)
	binary.LittleEndian.PutUint16(tiff[42:], 7)
	note := []byte("SYNTHETIC-OPAQUE-MAKERNOTE\x00\xff\x00\x80camera-specific offsets")
	binary.LittleEndian.PutUint32(tiff[44:], uint32(len(note)))
	binary.LittleEndian.PutUint32(tiff[48:], 56)
	tiff = append(tiff, note...)
	return append([]byte("Exif\x00\x00"), tiff...)
}

func withOpaqueSegments(base []byte, xmp []byte) []byte {
	out := bytes.Clone(base[:2])
	out = append(out, segment(0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))...)
	out = append(out, segment(0xe1, exifPayload())...)
	out = append(out, segment(0xe2, []byte("ICC_PROFILE\x00\x01\x02opaque profile one\xff"))...)
	out = append(out, segment(0xe2, []byte("ICC_PROFILE\x00\x02\x02opaque profile two\x00"))...)
	out = append(out, segment(0xed, []byte("Photoshop 3.0\x00unknown resource"))...)
	out = append(out, segment(0xef, []byte{0, 255, 1, 2, 3, 4})...)
	out = append(out, segment(0xfe, []byte("owned synthetic fixture"))...)
	if xmp != nil {
		out = append(out, 0xff, 0xff) // legal marker fill must also survive
		out = append(out, xmpSegment(xmp)...)
	}
	out = append(out, base[2:]...)
	return append(out, []byte("trailing bytes are opaque too")...)
}

func baselineJPEG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			im.Set(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 32), B: 99, A: 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, im, &jpeg.Options{Quality: 87}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// progressiveJPEG is an owned, valid 16x8 grayscale progressive JPEG with two
// scans, two MCUs per scan and restart markers, using one-symbol Huffman tables.
func progressiveJPEG() []byte {
	out := []byte{0xff, 0xd8}
	qt := bytes.Repeat([]byte{1}, 65)
	qt[0] = 0
	out = append(out, segment(0xdb, qt)...)
	out = append(out, segment(0xc2, []byte{8, 0, 8, 0, 16, 1, 1, 0x11, 0})...)
	dc := make([]byte, 18)
	dc[1] = 1
	ac := make([]byte, 18)
	ac[0] = 0x10
	ac[1] = 1
	out = append(out, segment(0xc4, append(dc, ac...))...)
	out = append(out, segment(0xdd, []byte{0, 1})...)
	out = append(out, segment(0xda, []byte{1, 1, 0, 0, 0, 0})...)
	out = append(out, 0x7f, 0xff, 0xd0, 0x7f)
	out = append(out, segment(0xda, []byte{1, 1, 0, 1, 63, 0})...)
	out = append(out, 0x7f, 0xff, 0xd0, 0x7f, 0xff, 0xd9)
	return out
}

func TestJPEGLosslessRewrite(t *testing.T) {
	ctx := context.Background()
	for name, base := range map[string][]byte{"baseline": baselineJPEG(t), "progressive-restarts": progressiveJPEG()} {
		for _, existing := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "-insert", true: "-merge"}[existing], func(t *testing.T) {
				var xmp []byte
				if existing {
					xmp = packet(`<u:opaque u:qname="q:Value">keep<!--comment--></u:opaque><xmp:Rating>1</xmp:Rating>`)
				}
				input := withOpaqueSegments(base, xmp)
				saved := bytes.Clone(input)
				originalImage, err := jpeg.Decode(bytes.NewReader(input))
				if err != nil {
					t.Fatal("invalid generated fixture", err)
				}
				before, err := FingerprintJPEG(ctx, bytes.NewReader(input))
				if err != nil {
					t.Fatal(err)
				}
				var output bytes.Buffer
				m := Metadata{Rating: ptr(5), Description: ptr("new caption"), Tags: ptr([]string{"one", "two"})}
				report, err := RewriteJPEG(ctx, bytes.NewReader(input), &output, m)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(input, saved) {
					t.Fatal("mutated source")
				}
				if !report.NonXMPUnchanged || report.Before != before || report.Before != report.After || report.HadXMP != existing {
					t.Fatalf("bad report %#v", report)
				}
				if report.Before.EXIFSegments != 1 || report.Before.ICCSegments != 2 || report.Before.ScanBytes == 0 {
					t.Fatal("missing preservation domains")
				}
				if report.InputHash == report.OutputHash || report.InputHash != hashHex(input) || report.OutputHash != hashHex(output.Bytes()) {
					t.Fatal("wrong full-content hashes")
				}
				if err := VerifyJPEGPreservation(ctx, bytes.NewReader(output.Bytes()), before); err != nil {
					t.Fatal(err)
				}
				after, err := parseJPEG(ctx, output.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				got, err := ParseXMP(after.packet)
				if err != nil || !reflect.DeepEqual(got, m) {
					t.Fatalf("%#v: %v", got, err)
				}
				if existing && !bytes.Contains(after.packet, []byte(`<u:opaque u:qname="q:Value">keep<!--comment--></u:opaque>`)) {
					t.Fatal("unknown XMP lost")
				}
				if !bytes.Contains(output.Bytes(), exifPayload()) {
					t.Fatal("EXIF/orientation/MakerNote altered")
				}
				rewrittenImage, err := jpeg.Decode(bytes.NewReader(output.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(originalImage, rewrittenImage) {
					t.Fatal("decoded pixels or dimensions changed")
				}
				// Independently remove XMP markers and compare all remaining bytes.
				strip := func(j *jpegContainer) []byte {
					var b bytes.Buffer
					for _, p := range j.parts {
						if p.xmp {
							b.Write(j.data[p.start : p.payloadStart-4])
						} else {
							b.Write(j.data[p.start:p.end])
						}
					}
					return b.Bytes()
				}
				original, err := parseJPEG(ctx, input)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(strip(original), strip(after)) {
					t.Fatal("non-XMP byte-level comparison failed")
				}
				// Verify stable no-op rewriting, including compressed progressive scans.
				var noop bytes.Buffer
				r, err := RewriteJPEG(ctx, bytes.NewReader(output.Bytes()), &noop, Metadata{})
				if err != nil || !bytes.Equal(noop.Bytes(), output.Bytes()) || r.InputHash != r.OutputHash {
					t.Fatal("no-op mismatch", err)
				}
			})
		}
	}
}

func TestJPEGRejectsUnsafeContainers(t *testing.T) {
	base := baselineJPEG(t)
	xmp := packet(`<xmp:Rating>1</xmp:Rating>`)
	cases := map[string][]byte{
		"orf":                []byte{'I', 'I', 'R', 'O', 8, 0, 0, 0},
		"empty":              nil,
		"truncated-soi":      {0xff, 0xd8},
		"no-eoi":             base[:len(base)-2],
		"bad-length":         {0xff, 0xd8, 0xff, 0xe1, 0, 1, 0xff, 0xd9},
		"short-length":       {0xff, 0xd8, 0xff, 0xe1, 0},
		"long-length":        {0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff, 0xff, 0xd9},
		"unexpected-restart": {0xff, 0xd8, 0xff, 0xd0, 0xff, 0xd9},
		"invalid-xmp":        withOpaqueSegments(base, []byte("<bad")),
		"duplicate-xmp":      append(append(bytes.Clone(base[:2]), append(xmpSegment(xmp), xmpSegment(xmp)...)...), base[2:]...),
		"conflicting-xmp":    append(append(bytes.Clone(base[:2]), append(xmpSegment(xmp), xmpSegment(packet(`<xmp:Rating>2</xmp:Rating>`))...)...), base[2:]...),
		"extended":           append(append(bytes.Clone(base[:2]), segment(0xe1, append(bytes.Clone(extendedXMP), []byte("opaque")...))...), base[2:]...),
		"extended-reference": withOpaqueSegments(base, packet(`<note:HasExtendedXMP xmlns:note="`+nsNote+`">guid</note:HasExtendedXMP>`)),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if _, err := RewriteJPEG(context.Background(), bytes.NewReader(b), &out, Metadata{Rating: ptr(3)}); err == nil {
				t.Fatal("accepted unsafe JPEG")
			}
		})
	}
	var out bytes.Buffer
	if _, err := RewriteJPEG(context.Background(), bytes.NewReader(base), &out, Metadata{Description: ptr(string(bytes.Repeat([]byte("a"), 65533)))}); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized APP1: %v", err)
	}
}

func TestJPEGNoopAndClearAbsent(t *testing.T) {
	input := withOpaqueSegments(baselineJPEG(t), nil)
	for _, m := range []Metadata{{}, {Clear: []Field{FieldRating}}} {
		var output bytes.Buffer
		if _, err := RewriteJPEG(context.Background(), bytes.NewReader(input), &output, m); err != nil || !bytes.Equal(input, output.Bytes()) {
			t.Fatal("absent no-op", err)
		}
	}
}

type cancelReader struct {
	cancel context.CancelFunc
	data   []byte
}

func (r *cancelReader) Read(b []byte) (int, error) {
	n := copy(b, r.data)
	r.data = r.data[n:]
	r.cancel()
	return n, nil
}

type cancelWriter struct{ cancel context.CancelFunc }

func (w cancelWriter) Write(b []byte) (int, error) { w.cancel(); return len(b), nil }

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

type stuckReader struct{}

func (stuckReader) Read([]byte) (int, error) { return 0, nil }

func TestJPEGContextAndIO(t *testing.T) {
	input := baselineJPEG(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if _, err := RewriteJPEG(ctx, bytes.NewReader(input), &out, Metadata{}); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if _, err := RewriteJPEG(ctx, &cancelReader{cancel: cancel, data: input}, &out, Metadata{}); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if _, err := RewriteJPEG(ctx, bytes.NewReader(input), cancelWriter{cancel}, Metadata{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		w    io.Writer
		want error
	}{{failWriter{}, io.ErrClosedPipe}, {shortWriter{}, io.ErrShortWrite}} {
		if _, err := RewriteJPEG(context.Background(), bytes.NewReader(input), tc.w, Metadata{}); !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
	if _, err := RewriteJPEG(context.Background(), stuckReader{}, &out, Metadata{}); !errors.Is(err, io.ErrNoProgress) {
		t.Fatal(err)
	}
	limited := &countedReader{ctx: context.Background(), r: bytes.NewReader([]byte("12345")), h: sha256.New(), n: MaxJPEGBytes - 4}
	if _, err := limited.Read(make([]byte, 32)); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
}

func TestJPEGVerificationDetectsNonXMPChanges(t *testing.T) {
	input := withOpaqueSegments(progressiveJPEG(), packet(`<xmp:Rating>1</xmp:Rating>`))
	want, err := FingerprintJPEG(context.Background(), bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, find := range [][]byte{[]byte("opaque profile one"), []byte("SYNTHETIC-OPAQUE"), []byte("unknown resource"), []byte("trailing bytes")} {
		changed := bytes.Clone(input)
		i := bytes.Index(changed, find)
		if i < 0 {
			t.Fatal("missing test target")
		}
		changed[i] ^= 1
		if err := VerifyJPEGPreservation(context.Background(), bytes.NewReader(changed), want); err == nil {
			t.Fatal("did not detect byte change")
		}
	}
	changed := bytes.Clone(input)
	i := bytes.Index(changed, []byte{0x7f, 0xff, 0xd0, 0x7f})
	changed[i] ^= 1
	if err := VerifyJPEGPreservation(context.Background(), bytes.NewReader(changed), want); err == nil {
		t.Fatal("did not detect entropy change")
	}
}

type repeatReader byte

func (v repeatReader) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = byte(v)
	}
	return len(b), nil
}

func TestJPEGStreamsLargeFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("large bounded streaming test")
	}
	const trailing = 300 << 20
	base := progressiveJPEG()
	r := io.MultiReader(bytes.NewReader(base), io.LimitReader(repeatReader('p'), trailing))
	report, err := RewriteJPEG(context.Background(), r, io.Discard, Metadata{Provenance: &Provenance{LibraryID: "library", PhotoID: "photo"}})
	if err != nil {
		t.Fatal(err)
	}
	if !report.NonXMPUnchanged || report.InputBytes != int64(len(base)+trailing) || report.OutputBytes <= report.InputBytes {
		t.Fatalf("%#v", report)
	}
}

func TestJPEGInspectionAndLateXMP(t *testing.T) {
	ctx := context.Background()
	p := packet(`<xmp:Rating>2</xmp:Rating><u:opaque>q:Keep</u:opaque>`)
	base := progressiveJPEG()
	input := append(bytes.Clone(base[:len(base)-2]), xmpSegment(p)...)
	input = append(input, base[len(base)-2:]...)
	v, err := InspectJPEG(ctx, bytes.NewReader(input))
	if err != nil || !v.HasXMP || v.Metadata.Rating == nil || *v.Metadata.Rating != 2 || v.Hash != hashHex(input) {
		t.Fatalf("%#v: %v", v, err)
	}
	var out bytes.Buffer
	if _, err := RewriteJPEG(ctx, bytes.NewReader(input), &out, Metadata{Rating: ptr(4)}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("late-XMP rewrite must fail closed: %v", err)
	}
}

func FuzzJPEG(f *testing.F) {
	f.Add(progressiveJPEG())
	f.Add([]byte{0xff, 0xd8, 0xff, 0xd9})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<20 {
			return
		}
		var out bytes.Buffer
		report, err := RewriteJPEG(context.Background(), bytes.NewReader(b), &out, Metadata{Rating: ptr(4)})
		if err == nil {
			if !report.NonXMPUnchanged {
				t.Fatal("preservation violated")
			}
			if err := VerifyJPEGPreservation(context.Background(), bytes.NewReader(out.Bytes()), report.Before); err != nil {
				t.Fatal(err)
			}
		}
	})
}
