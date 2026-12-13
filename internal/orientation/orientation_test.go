package orientation_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"testing"

	"github.com/otuschhoff/piclib/internal/orientation"
)

func tiffFixture(order binary.ByteOrder, magic uint16) []byte {
	b := make([]byte, 320)
	copy(b, "II")
	if order == binary.BigEndian {
		copy(b, "MM")
	}
	order.PutUint16(b[2:], magic)
	order.PutUint32(b[4:], 8)
	order.PutUint16(b[8:], 4)
	entry := func(off int, tag, typ uint16, count, value uint32) {
		order.PutUint16(b[off:], tag)
		order.PutUint16(b[off+2:], typ)
		order.PutUint32(b[off+4:], count)
		order.PutUint32(b[off+8:], value)
	}
	entry(10, 0x112, 3, 1, 0)
	order.PutUint16(b[18:], 6)
	copy(b[20:], []byte{0xaa, 0x55}) // Preserve unused inline padding too.
	entry(22, 0x8769, 4, 1, 80)
	entry(34, 0x111, 4, 1, 192)
	entry(46, 0x117, 4, 1, 128)
	order.PutUint16(b[80:], 1)
	entry(82, 0x927c, 7, 32, 128)
	copy(b[128:], "MakerNote\x00opaque absolute offsets")
	for i := 192; i < len(b); i++ {
		b[i] = byte(i * 73)
	}
	return b
}

func segment(marker byte, data []byte) []byte {
	b := []byte{0xff, marker, 0, 0}
	binary.BigEndian.PutUint16(b[2:], uint16(len(data)+2))
	return append(b, data...)
}

func exifSegment(tiff []byte) []byte {
	return segment(0xe1, append([]byte("Exif\x00\x00"), tiff...))
}

func jpegFixture(metadata ...[]byte) []byte {
	b := []byte{0xff, 0xd8}
	b = append(b, segment(0xe0, []byte("JFIF\x00opaque"))...)
	for _, m := range metadata {
		b = append(b, m...)
	}
	b = append(b, segment(0xe2, []byte("ICC_PROFILE\x00opaque\xff\x00"))...)
	b = append(b, segment(0xc0, []byte{8, 0, 1, 0, 1, 1, 1, 0x11, 0})...)
	b = append(b, segment(0xda, []byte{1, 1, 0, 0, 63, 0})...)
	b = append(b, 23, 0xff, 0, 98, 0xff, 0xd0, 12, 0xff, 0, 0xff, 0xd9)
	return b
}

func rewrite(t *testing.T, data []byte, format string, target int) ([]byte, orientation.Report) {
	t.Helper()
	original := bytes.Clone(data)
	var out bytes.Buffer
	report, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), &out, format, target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, original) {
		t.Fatal("source mutated")
	}
	if report.InputHash != fmt.Sprintf("%x", sha256.Sum256(data)) ||
		report.OutputHash != fmt.Sprintf("%x", sha256.Sum256(out.Bytes())) ||
		report.InputBytes != int64(len(data)) || report.OutputBytes != int64(out.Len()) ||
		report.After != target {
		t.Fatalf("incorrect report: %+v", report)
	}
	return out.Bytes(), report
}

func TestRewriteAllTransforms(t *testing.T) {
	t.Parallel()
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, magic := range []uint16{42, 0x4f52, 0x5352} {
			for target := 1; target <= 8; target++ {
				t.Run(fmt.Sprintf("orf/%s/%04x/%d", order, magic, target), func(t *testing.T) {
					src := tiffFixture(order, magic)
					want := bytes.Clone(src)
					order.PutUint16(want[18:], uint16(target))
					got, report := rewrite(t, src, "orf", target)
					if !bytes.Equal(got, want) || report.Before != 6 {
						t.Fatal("non-orientation bytes changed, or wrong previous orientation")
					}
					again, second := rewrite(t, src, "orf", target)
					if !bytes.Equal(again, got) || second != report {
						t.Fatal("not deterministic")
					}
				})
			}
		}
		for target := 1; target <= 8; target++ {
			for _, format := range []string{"jpeg", "jpg"} {
				t.Run(fmt.Sprintf("%s/%s/%d", format, order, target), func(t *testing.T) {
					exif := tiffFixture(order, 42)
					src := jpegFixture(exifSegment(exif))
					want := bytes.Clone(src)
					at := bytes.Index(want, []byte("Exif\x00\x00")) + 6 + 18
					order.PutUint16(want[at:], uint16(target))
					got, report := rewrite(t, src, format, target)
					if !bytes.Equal(got, want) || report.Before != 6 {
						t.Fatal("JPEG compressed/ICC/MakerNote/non-orientation bytes changed")
					}
					identity, report := rewrite(t, got, format, target)
					if !bytes.Equal(identity, got) || report.InputHash != report.OutputHash {
						t.Fatal("identity rewrite changed bytes")
					}
				})
			}
		}
	}
}

func TestRewriteJPEGInsertion(t *testing.T) {
	t.Parallel()
	for target := 1; target <= 8; target++ {
		t.Run(fmt.Sprint(target), func(t *testing.T) {
			src := jpegFixture()
			got, report := rewrite(t, src, "jpeg", target)
			if report.Before != 1 || len(got) != len(src)+36 ||
				!bytes.Equal(got[:2], src[:2]) || !bytes.Equal(got[38:], src[2:]) {
				t.Fatal("insertion did not preserve original bytes")
			}
			again, check := rewrite(t, got, "jpeg", target)
			if !bytes.Equal(again, got) || check.Before != target {
				t.Fatal("inserted EXIF is not readable/idempotent")
			}
		})
	}
}

func TestRewriteHarmlessXMPPreserved(t *testing.T) {
	t.Parallel()
	packets := []struct {
		name string
		xml  string
	}{
		{"ordinary-tags", `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:tiff="http://ns.adobe.com/tiff/1.0/" rdf:about="">
   <dc:subject><rdf:Bag><rdf:li>landscape</rdf:li><rdf:li>日本</rdf:li></rdf:Bag></dc:subject>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
   <?xpacket end="w"?>`},
		{"text-is-not-property", `<root>&lt;tiff:Orientation&gt;6&lt;/tiff:Orientation&gt;</root>`},
		{"cdata-is-not-property", `<root><![CDATA[<whatever:Orientation value="6"/> tiff:Orientation="6"]]></root>`},
		{"attribute-value-is-not-property", `<root description="tiff:Orientation=&quot;6&quot;"/>`},
		{"comment-is-not-property", `<root><!-- <Orientation>6</Orientation> --></root>`},
		{"processing-instruction-is-not-property", `<?xpacket Orientation="6"?><root/>`},
		{"namespace-scope", `<root xmlns:a="urn:one"><child xmlns:a="urn:two" a:value="yes"/><a:child/></root>`},
		{"default-namespace", `<root xmlns="urn:one"><child xmlns=""><leaf xml:lang="en"/></child></root>`},
		{"xml-declaration-and-bom", "\xef\xbb\xbf" + `<?xml version="1.0" encoding="UTF-8"?><root/>`},
	}
	for _, packet := range packets {
		for _, existingEXIF := range []bool{false, true} {
			for target := 1; target <= 8; target++ {
				t.Run(fmt.Sprintf("%s/exif=%t/target=%d", packet.name, existingEXIF, target), func(t *testing.T) {
					xmp := segment(0xe1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), packet.xml...))
					var src, want []byte
					if existingEXIF {
						tiff := tiffFixture(binary.LittleEndian, 42)
						src = jpegFixture(xmp, exifSegment(tiff))
						binary.LittleEndian.PutUint16(tiff[18:], uint16(target))
						want = jpegFixture(xmp, exifSegment(tiff))
					} else {
						src = jpegFixture(xmp)
					}
					got, _ := rewrite(t, src, "jpeg", target)
					if existingEXIF {
						if !bytes.Equal(got, want) {
							t.Fatal("XMP or non-orientation bytes changed")
						}
					} else if !bytes.Equal(got[38:], src[2:]) {
						t.Fatal("XMP or source bytes changed during EXIF insertion")
					}
					again, _ := rewrite(t, got, "jpeg", target)
					if !bytes.Equal(again, got) {
						t.Fatal("XMP rewrite is not idempotent")
					}
				})
			}
		}
	}
}

func TestRewriteRefusesUnsafeXMP(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		xml  string
		want error
	}{
		{"plain-element", `<root><Orientation>6</Orientation></root>`, orientation.ErrUnsupported},
		{"plain-attribute", `<root Orientation="6"/>`, orientation.ErrUnsupported},
		{"arbitrary-prefix-element", `<root xmlns:z="urn:unrelated"><z:Orientation>6</z:Orientation></root>`, orientation.ErrUnsupported},
		{"arbitrary-prefix-attribute", `<root xmlns:z="urn:unrelated" z:Orientation="6"/>`, orientation.ErrUnsupported},
		{"default-namespace-element", `<root xmlns="urn:unrelated"><Orientation>6</Orientation></root>`, orientation.ErrUnsupported},
		{"already-target", `<root xmlns:tiff="http://ns.adobe.com/tiff/1.0/" tiff:Orientation="3"/>`, orientation.ErrUnsupported},
		{"empty-property", `<root><Orientation/></root>`, orientation.ErrUnsupported},
		{"namespace-declaration-attribute", `<root xmlns:Orientation="urn:unrelated"/>`, orientation.ErrUnsupported},
		{"extended-reference", `<root xmlns:n="http://ns.adobe.com/xmp/note/" n:HasExtendedXMP="opaque"/>`, orientation.ErrUnsupported},
		{"extended-element", `<root><HasExtendedXMP>opaque</HasExtendedXMP></root>`, orientation.ErrUnsupported},
		{"empty", "", orientation.ErrUnsupported},
		{"only-comment", `<!-- hello -->`, orientation.ErrUnsupported},
		{"incomplete", `<root>`, orientation.ErrUnsupported},
		{"mismatched", `<root><child></root>`, orientation.ErrUnsupported},
		{"unexpected-close", `</root>`, orientation.ErrUnsupported},
		{"multiple-roots", `<root/><other/>`, orientation.ErrUnsupported},
		{"leading-text", `garbage<root/>`, orientation.ErrUnsupported},
		{"trailing-text", `<root/>garbage`, orientation.ErrUnsupported},
		{"non-xml-whitespace", "<root/>\u00a0", orientation.ErrUnsupported},
		{"trailing-nul", "<root/>\x00", orientation.ErrUnsupported},
		{"unescaped-ampersand", `<root>tags & other</root>`, orientation.ErrUnsupported},
		{"undefined-entity", `<root>&unknown;</root>`, orientation.ErrUnsupported},
		{"doctype", `<!DOCTYPE root [<!ENTITY sample "hidden">]><root/>`, orientation.ErrUnsupported},
		{"duplicate-attribute", `<root tag="one" tag="two"/>`, orientation.ErrUnsupported},
		{"duplicate-expanded-attribute", `<root xmlns:a="urn:same" xmlns:b="urn:same" a:tag="one" b:tag="two"/>`, orientation.ErrUnsupported},
		{"unbound-prefix-element", `<missing:root/>`, orientation.ErrUnsupported},
		{"unbound-prefix-attribute", `<root missing:tag="one"/>`, orientation.ErrUnsupported},
		{"reserved-xml-prefix", `<root xmlns:xml="urn:other"/>`, orientation.ErrUnsupported},
		{"reserved-xmlns-prefix", `<root xmlns:xmlns="urn:other"/>`, orientation.ErrUnsupported},
		{"empty-namespace-prefix", `<root xmlns:a=""/>`, orientation.ErrUnsupported},
		{"xml-declaration-after-root", `<root/><?xml version="1.0"?>`, orientation.ErrUnsupported},
		{"excessive-nesting", string(bytes.Repeat([]byte("<a>"), 65)) + string(bytes.Repeat([]byte("</a>"), 65)), orientation.ErrLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			xmp := segment(0xe1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), tt.xml...))
			src := jpegFixture(exifSegment(tiffFixture(binary.LittleEndian, 42)), xmp)
			var out bytes.Buffer
			report, err := orientation.Rewrite(t.Context(), bytes.NewReader(src), int64(len(src)), &out, "jpeg", 3)
			if !errors.Is(err, tt.want) || out.Len() != 0 || report != (orientation.Report{}) {
				t.Fatalf("report=%+v err=%v output=%d", report, err, out.Len())
			}
		})
	}
}

func TestRewriteRealJPEGPreservesPixels(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 19, 13))
	for y := 0; y < 13; y++ {
		for x := 0; x < 19; x++ {
			img.Set(x, y, color.RGBA{byte(x * 13), byte(y * 19), byte(x * y), 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, nil); err != nil {
		t.Fatal(err)
	}
	before, err := jpeg.Decode(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for target := 1; target <= 8; target++ {
		t.Run(fmt.Sprint(target), func(t *testing.T) {
			data, _ := rewrite(t, encoded.Bytes(), "jpeg", target)
			after, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < 13; y++ {
				for x := 0; x < 19; x++ {
					if before.At(x, y) != after.At(x, y) {
						t.Fatal("decoded pixel changed")
					}
				}
			}
		})
	}
}

func TestRewriteRefusesUnsafeTIFF(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		edit func([]byte) []byte
	}{
		{"missing", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[10:], 0x110); return b }},
		{"duplicate", func(b []byte) []byte { copy(b[34:46], b[10:22]); return b }},
		{"wrong-type", func(b []byte) []byte { b[12] = 4; return b }},
		{"wrong-count", func(b []byte) []byte { b[14] = 2; return b }},
		{"zero-orientation", func(b []byte) []byte { b[18] = 0; return b }},
		{"invalid-orientation", func(b []byte) []byte { b[18] = 9; return b }},
		{"bad-order", func(b []byte) []byte { b[0] = 'Z'; return b }},
		{"bigtiff", func(b []byte) []byte { b[2] = 43; return b }},
		{"odd-ifd", func(b []byte) []byte { b[4] = 9; return b }},
		{"ifd-in-header", func(b []byte) []byte { b[4] = 2; return b }},
		{"ifd-outside", func(b []byte) []byte { b[7] = 255; return b }},
		{"truncated-table", func(b []byte) []byte { return b[:40] }},
		{"huge-count", func(b []byte) []byte { b[8], b[9] = 255, 255; return b }},
		{"invalid-field-type", func(b []byte) []byte { b[84] = 99; return b }},
		{"zero-field-count", func(b []byte) []byte { b[86] = 0; return b }},
		{"maker-note-outside", func(b []byte) []byte { b[93] = 255; return b }},
		{"maker-note-overlap", func(b []byte) []byte { b[90] = 18; return b }},
		{"pointer-overlap", func(b []byte) []byte { b[30] = 18; return b }},
		{"pointer-outside", func(b []byte) []byte { b[33] = 255; return b }},
		{"pointer-type", func(b []byte) []byte { b[24] = 3; return b }},
		{"sensor-overlap", func(b []byte) []byte { b[42] = 18; return b }},
		{"sensor-outside", func(b []byte) []byte { b[45] = 255; return b }},
		{"sensor-length-outside", func(b []byte) []byte { b[57] = 255; return b }},
		{"sensor-offset-unpaired", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[46:], 0x118); return b }},
		{"duplicate-sensor-offset", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[46:], 0x111); return b }},
		{"sensor-offset-type", func(b []byte) []byte { b[36] = 7; return b }},
		{"cycle", func(b []byte) []byte { b[94] = 8; return b }},
		{"next-ifd-overlap", func(b []byte) []byte { b[58] = 18; return b }},
		{"nested-table-overlap", func(b []byte) []byte {
			b[30] = 6
			return b
		}},
		{"primary-xmp", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[46:], 700); return b }},
		{"nested-xmp", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[82:], 700); return b }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.edit(tiffFixture(binary.LittleEndian, 42))
			for _, format := range []string{"orf", "jpeg"} {
				t.Run(format, func(t *testing.T) {
					data := src
					if format == "jpeg" {
						data = jpegFixture(exifSegment(src))
					}
					var out bytes.Buffer
					_, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), &out, format, 2)
					if !errors.Is(err, orientation.ErrUnsupported) || out.Len() != 0 {
						t.Fatalf("got %v, output=%d", err, out.Len())
					}
				})
			}
		})
	}
}

func TestRewriteRefusesUnsafeJPEG(t *testing.T) {
	t.Parallel()
	exif := exifSegment(tiffFixture(binary.LittleEndian, 42))
	good := jpegFixture(exif)
	tests := []struct {
		name string
		data []byte
	}{
		{"no-soi", []byte("not JPEG")},
		{"duplicate-exif", jpegFixture(exif, exif)},
		{"xmp-attribute", jpegFixture(exif, segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<rdf tiff:Orientation=\"6\"/>")))},
		{"xmp-element-alias", jpegFixture(segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<z:Orientation xmlns:z=\"http://ns.adobe.com/tiff/1.0/\">6</z:Orientation>")))},
		{"extended-xmp", jpegFixture(segment(0xe1, []byte("http://ns.adobe.com/xmp/extension/\x00opaque")))},
		{"unknown-app1", jpegFixture(segment(0xe1, []byte("unknown")))},
		{"photoshop-xmp", jpegFixture(segment(0xed, []byte("Photoshop 3.0\x008BIM\x04\x24XMP")))},
		{"multi-picture", jpegFixture(segment(0xe2, []byte("MPF\x00opaque")))},
		{"bad-exif-header", jpegFixture(segment(0xe1, []byte("Exif\x00Zgarbage")))},
		{"short-exif", jpegFixture(exifSegment([]byte{1, 2}))},
		{"olympus-in-exif", jpegFixture(exifSegment(tiffFixture(binary.LittleEndian, 0x4f52)))},
		{"trailer", append(bytes.Clone(good), 0)},
		{"missing-eoi", good[:len(good)-2]},
		{"missing-scan", []byte{0xff, 0xd8, 0xff, 0xd9}},
		{"stuff-outside-scan", []byte{0xff, 0xd8, 0xff, 0}},
		{"restart-outside-scan", []byte{0xff, 0xd8, 0xff, 0xd0}},
		{"data-outside-scan", []byte{0xff, 0xd8, 42}},
		{"invalid-length", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 1}},
		{"short-length", []byte{0xff, 0xd8, 0xff, 0xe0, 0}},
		{"oversize-length", []byte{0xff, 0xd8, 0xff, 0xe0, 255, 255}},
		{"embedded-soi", []byte{0xff, 0xd8, 0xff, 0xd8}},
		{"scan-before-frame", append([]byte{0xff, 0xd8}, segment(0xda, []byte{1, 1, 0, 0, 63, 0})...)},
		{"bad-frame", jpegFixture(segment(0xc0, []byte{8}))},
		{"duplicate-frame", jpegFixture(segment(0xc0, []byte{8, 0, 1, 0, 1, 1, 1, 0x11, 0}))},
		{"bad-restart-length", jpegFixture(segment(0xdd, []byte{1}))},
		{"empty-quantization-table", jpegFixture(segment(0xdb, nil))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := orientation.Rewrite(t.Context(), bytes.NewReader(tt.data), int64(len(tt.data)), &out, "jpeg", 3)
			if err == nil || out.Len() != 0 {
				t.Fatalf("got %v, output=%d", err, out.Len())
			}
		})
	}
}

func TestRewriteJPEGMultipleScansAndLateMetadata(t *testing.T) {
	t.Parallel()
	first := jpegFixture(exifSegment(tiffFixture(binary.LittleEndian, 42)))
	first[bytes.Index(first, []byte{0xff, 0xc0})+1] = 0xc2
	prefix := bytes.Clone(first[:len(first)-2])
	secondScan := segment(0xda, []byte{1, 1, 0, 1, 63, 0})
	src := append(bytes.Clone(prefix), secondScan...)
	src = append(src, 71, 0xff, 0, 90, 0xff, 0xd9)
	got, _ := rewrite(t, src, "jpeg", 3)
	if !bytes.Equal(src[len(src)-len(secondScan)-7:], got[len(got)-len(secondScan)-7:]) {
		t.Fatal("second compressed scan changed")
	}
	for _, tt := range []struct {
		name string
		tail []byte
	}{
		{"late-exif", append(exifSegment(tiffFixture(binary.LittleEndian, 42)), 0xff, 0xd9)},
		{"late-xmp", append(segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00XMP")), 0xff, 0xd9)},
		{"ambiguous-stuffing", []byte{0xff, 0xff, 0, 0xff, 0xd9}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := append(bytes.Clone(prefix), tt.tail...)
			var out bytes.Buffer
			_, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), &out, "jpeg", 1)
			if !errors.Is(err, orientation.ErrUnsupported) || out.Len() != 0 {
				t.Fatalf("got %v output=%d", err, out.Len())
			}
		})
	}
}

func TestRewriteBoundedStreaming(t *testing.T) {
	t.Parallel()
	data := append(tiffFixture(binary.BigEndian, 0x4f52), make([]byte, 2<<20)...)
	binary.BigEndian.PutUint32(data[54:], uint32(len(data)-192))
	for i := 320; i < len(data); i++ {
		data[i] = byte(i * 83)
	}
	var readBytes, writtenBytes int64
	reader := readFunc(func(p []byte, off int64) (int, error) {
		if len(p) > 64<<10 {
			t.Fatalf("unbounded streaming read: %d", len(p))
		}
		n, err := bytes.NewReader(data).ReadAt(p, off)
		readBytes += int64(n)
		return n, err
	})
	writer := writeFunc(func(p []byte) (int, error) {
		if len(p) > 64<<10 {
			t.Fatalf("unbounded streaming write: %d", len(p))
		}
		writtenBytes += int64(len(p))
		return len(p), nil
	})
	report, err := orientation.Rewrite(t.Context(), reader, int64(len(data)), writer, "orf", 8)
	if err != nil || report.InputBytes != int64(len(data)) || writtenBytes != int64(len(data)) || readBytes < int64(len(data)) {
		t.Fatalf("report=%+v read=%d written=%d err=%v", report, readBytes, writtenBytes, err)
	}
	// Exactly the size ceiling passes argument validation, without allocating or
	// reading a 512 MiB fixture.
	sentinel := errors.New("stop at header read")
	_, err = orientation.Rewrite(t.Context(), readFunc(func([]byte, int64) (int, error) {
		return 0, sentinel
	}), 512<<20, io.Discard, "orf", 1)
	if !errors.Is(err, sentinel) {
		t.Fatalf("size ceiling rejected: %v", err)
	}
}

func TestRewriteDirectoryAndParserLimits(t *testing.T) {
	t.Parallel()
	t.Run("directory-cycle", func(t *testing.T) {
		data := tiffFixture(binary.LittleEndian, 42)
		data[94] = 80
		_, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), io.Discard, "orf", 1)
		if !errors.Is(err, orientation.ErrUnsupported) {
			t.Fatal(err)
		}
	})
	t.Run("directory-work-limit", func(t *testing.T) {
		data := append(tiffFixture(binary.LittleEndian, 42), make([]byte, 65535*12+6)...)
		binary.LittleEndian.PutUint32(data[94:], 320)
		binary.LittleEndian.PutUint16(data[320:], 65535)
		_, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), io.Discard, "orf", 1)
		if !errors.Is(err, orientation.ErrLimit) {
			t.Fatal(err)
		}
	})
	t.Run("jpeg-marker-limit", func(t *testing.T) {
		data := []byte{0xff, 0xd8}
		for i := 0; i < 65537; i++ {
			data = append(data, 0xff, 0xfe, 0, 2)
		}
		_, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), io.Discard, "jpeg", 1)
		if !errors.Is(err, orientation.ErrLimit) {
			t.Fatal(err)
		}
	})
	t.Run("stuffing-does-not-consume-marker-budget", func(t *testing.T) {
		data := jpegFixture()
		data = append(bytes.Clone(data[:len(data)-2]), bytes.Repeat([]byte{0xff, 0}, 65537)...)
		data = append(data, 0xff, 0xd9)
		rewrite(t, data, "jpeg", 1)
	})
}

type readFunc func([]byte, int64) (int, error)

func (f readFunc) ReadAt(p []byte, off int64) (int, error) { return f(p, off) }

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(p []byte) (int, error) { return f(p) }

func TestRewriteErrors(t *testing.T) {
	t.Parallel()
	src := tiffFixture(binary.LittleEndian, 42)
	sentinel := errors.New("injected I/O error")
	short := writeFunc(func(p []byte) (int, error) { return len(p) - 1, nil })
	tests := []struct {
		name   string
		ctx    context.Context
		input  io.ReaderAt
		size   int64
		output io.Writer
		format string
		target int
		want   error
	}{
		{"size-limit", t.Context(), bytes.NewReader(src), 512<<20 + 1, io.Discard, "orf", 1, orientation.ErrLimit},
		{"negative-size", t.Context(), bytes.NewReader(src), -1, io.Discard, "orf", 1, nil},
		{"invalid-target-zero", t.Context(), bytes.NewReader(src), int64(len(src)), io.Discard, "orf", 0, nil},
		{"invalid-target-nine", t.Context(), bytes.NewReader(src), int64(len(src)), io.Discard, "orf", 9, nil},
		{"unknown-format", t.Context(), bytes.NewReader(src), int64(len(src)), io.Discard, "png", 1, orientation.ErrUnsupported},
		{"uppercase-format", t.Context(), bytes.NewReader(src), int64(len(src)), io.Discard, "ORF", 1, orientation.ErrUnsupported},
		{"nil-reader", t.Context(), nil, int64(len(src)), io.Discard, "orf", 1, nil},
		{"nil-writer", t.Context(), bytes.NewReader(src), int64(len(src)), nil, "orf", 1, nil},
		{"short-writer", t.Context(), bytes.NewReader(src), int64(len(src)), short, "orf", 1, io.ErrShortWrite},
		{"writer-error", t.Context(), bytes.NewReader(src), int64(len(src)), writeFunc(func([]byte) (int, error) { return 0, sentinel }), "orf", 1, sentinel},
		{"reader-error", t.Context(), readFunc(func([]byte, int64) (int, error) { return 0, sentinel }), int64(len(src)), io.Discard, "orf", 1, sentinel},
		{"short-reader", t.Context(), readFunc(func([]byte, int64) (int, error) { return 0, nil }), int64(len(src)), io.Discard, "orf", 1, io.ErrUnexpectedEOF},
		{"invalid-reader-count", t.Context(), readFunc(func(p []byte, _ int64) (int, error) { return len(p) + 1, nil }), int64(len(src)), io.Discard, "orf", 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := orientation.Rewrite(tt.ctx, tt.input, tt.size, tt.output, tt.format, tt.target)
			if err == nil || tt.want != nil && !errors.Is(err, tt.want) || report != (orientation.Report{}) {
				t.Fatalf("report=%+v err=%v want=%v", report, err, tt.want)
			}
		})
	}
}

func TestRewriteCancellationAndStreamingErrors(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"orf", "jpeg"} {
		for _, stage := range []string{"before", "validation", "stream-read", "stream-write", "last-write"} {
			t.Run(format+"/"+stage, func(t *testing.T) {
				data := tiffFixture(binary.LittleEndian, 42)
				if format == "jpeg" {
					data = jpegFixture(exifSegment(data))
				}

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if stage == "before" {
					cancel()
				}
				writing := false
				reader := readFunc(func(p []byte, off int64) (int, error) {
					n, err := bytes.NewReader(data).ReadAt(p, off)
					if stage == "validation" || stage == "stream-read" && writing {
						cancel()
					}
					return n, err
				})
				writer := writeFunc(func(p []byte) (int, error) {
					writing = true
					if stage == "stream-write" || stage == "last-write" && bytes.Contains(p, data[len(data)-8:]) {
						cancel()
					}
					return len(p), nil
				})
				report, err := orientation.Rewrite(ctx, reader, int64(len(data)), writer, format, 8)
				if !errors.Is(err, context.Canceled) || report != (orientation.Report{}) {
					t.Fatalf("report=%+v err=%v", report, err)
				}
			})
		}
	}
	t.Run("reader-error-after-validation", func(t *testing.T) {
		data := tiffFixture(binary.LittleEndian, 42)
		sentinel := errors.New("sensor read failed")
		reader := readFunc(func(p []byte, off int64) (int, error) {
			if off >= 20 {
				if len(p) > 100 {
					return 0, sentinel
				}
			}
			return bytes.NewReader(data).ReadAt(p, off)
		})
		_, err := orientation.Rewrite(t.Context(), reader, int64(len(data)), io.Discard, "orf", 4)
		if !errors.Is(err, sentinel) {
			t.Fatalf("got %v", err)
		}
	})
}

func FuzzRewrite(f *testing.F) {
	f.Add(tiffFixture(binary.LittleEndian, 0x4f52), false, uint8(6))
	f.Add(tiffFixture(binary.BigEndian, 42), false, uint8(1))
	f.Add(jpegFixture(exifSegment(tiffFixture(binary.BigEndian, 42))), true, uint8(8))
	f.Add(jpegFixture(), true, uint8(3))
	f.Add(jpegFixture(segment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<root xmlns:a=\"urn:a\" a:tag=\"hello\"/>"))), true, uint8(4))
	f.Fuzz(func(t *testing.T, data []byte, jpeg bool, target uint8) {
		format := "orf"
		if jpeg {
			format = "jpeg"
		}
		var output bytes.Buffer
		report, err := orientation.Rewrite(t.Context(), bytes.NewReader(data), int64(len(data)), &output, format, int(target))
		if err != nil {
			return
		}
		if target < 1 || target > 8 || report.OutputBytes != int64(output.Len()) {
			t.Fatal("invalid success")
		}
		var again bytes.Buffer
		second, err := orientation.Rewrite(t.Context(), bytes.NewReader(output.Bytes()), int64(output.Len()), &again, format, int(target))
		if err != nil || !bytes.Equal(again.Bytes(), output.Bytes()) || second.Before != int(target) {
			t.Fatalf("rewrite is not idempotent: %v", err)
		}
	})
}
