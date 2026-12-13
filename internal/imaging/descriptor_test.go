package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"github.com/otuschhoff/piclib/internal/metadata"
)

func TestConcurrentDescriptorRendersAreNotSerialized(t *testing.T) {
	tools := descriptorTools(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, release, err := tools.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release() }()
	var group sync.WaitGroup
	for range 16 {
		file := descriptorSource(t, encodedRaster(t, "JPEG"))
		group.Go(func() {
			preview, err := tools.RenderFile(ctx, file, 320, false)
			if err != nil || len(preview.JPEG) == 0 || preview.Provenance.Width != 48 {
				t.Errorf("parallel render failed behind an admitted renderer: %+v %v", preview.Provenance, err)
			}
		})
	}
	group.Wait()
}

func TestPixelWorkingBudgetWaitsAndRecoversAfterCancellation(t *testing.T) {
	tools := descriptorTools(t)
	release, err := tools.acquirePixels(t.Context(), 8000, 8000)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release() }()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if done, err := tools.acquirePixels(ctx, 8000, 8000); done != nil || !errors.Is(err, context.DeadlineExceeded) {
		if done != nil {
			done()
		}
		t.Fatal("oversubscribed pixel work did not wait for memory", err)
	}
	release()
	release = func() {}
	done, err := tools.acquirePixels(t.Context(), 8000, 8000)
	if err != nil {
		t.Fatal("canceled waiter leaked memory admission", err)
	}
	done()
}

func TestConcurrentDescriptorExifResultsRemainIndependent(t *testing.T) {
	tools := descriptorTools(t)
	var group sync.WaitGroup
	start := make(chan struct{})
	for index := range 16 {
		orientation := uint16(index%8 + 1)
		data := encodedRaster(t, "JPEG")
		exif := make([]byte, 26)
		copy(exif, "II*\x00")
		binary.LittleEndian.PutUint32(exif[4:], 8)
		binary.LittleEndian.PutUint16(exif[8:], 1)
		binary.LittleEndian.PutUint16(exif[10:], 0x0112)
		binary.LittleEndian.PutUint16(exif[12:], 3)
		binary.LittleEndian.PutUint32(exif[14:], 1)
		binary.LittleEndian.PutUint16(exif[18:], orientation)
		segment := append([]byte{0xff, 0xe1, 0, byte(8 + len(exif))}, []byte("Exif\x00\x00")...)
		segment = append(segment, exif...)
		data = append(append(append([]byte{}, data[:2]...), segment...), data[2:]...)
		file := descriptorSource(t, data)
		group.Go(func() {
			<-start
			info, err := tools.ReadFileInfo(t.Context(), file)
			if err != nil || info.MetadataError != "" || info.Metadata.Orientation != int(orientation) || info.Width != 48 {
				t.Errorf("concurrent metadata crossed files: orientation=%d info=%+v error=%v", orientation, info, err)
			}
		})
	}
	close(start)
	group.Wait()
}

func descriptorSource(t *testing.T, data []byte) *os.File {
	t.Helper()
	dir, err := os.MkdirTemp(".", ".imaging-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "misleading.orf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func descriptorTools(t *testing.T) *Tools {
	t.Helper()
	tools, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func encodedRaster(t *testing.T, format string) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, 48, 32))
	for i := range source.Pix {
		source.Pix[i] = 128
	}
	var data bytes.Buffer
	var err error
	switch format {
	case "JPEG":
		err = jpeg.Encode(&data, source, nil)
	case "PNG":
		err = png.Encode(&data, source)
	case "TIFF":
		err = tiff.Encode(&data, source, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestDescriptorRasterAPIs(t *testing.T) {
	for _, format := range []string{"JPEG", "PNG", "TIFF"} {
		t.Run(format, func(t *testing.T) {
			tools := descriptorTools(t)
			data := encodedRaster(t, format)
			file := descriptorSource(t, data)
			if err := os.Rename(file.Name(), file.Name()+".renamed"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				file.Seek(0, io.SeekEnd)
				info, err := tools.ReadFileInfo(context.Background(), file)
				if err != nil || info.Format != format || info.Width != 48 || info.Height != 32 || info.Metadata.Orientation != 1 || info.MetadataError != "" ||
					info.Metadata.Tool != metadata.GoExifModule || info.Metadata.ToolVersion != metadata.GoExifVersion {
					t.Fatalf("info: %+v, %v", info, err)
				}
				if format == "PNG" && (info.Metadata.Present || !info.Metadata.Assumed) {
					t.Fatalf("PNG without eXIf must report assumed orientation: %+v", info.Metadata)
				}
				file.Seek(0, io.SeekEnd)
				preview, err := tools.RenderFile(context.Background(), file, 32, false)
				if err != nil {
					t.Fatal(err)
				}
				if offset, err := file.Seek(0, io.SeekCurrent); err != nil || offset != int64(len(data)) {
					t.Fatalf("offset-independent imaging changed source position: %d %v", offset, err)
				}
				config, err := jpeg.DecodeConfig(bytes.NewReader(preview.JPEG))
				if err != nil || config.Width != 32 || config.Height != 21 ||
					preview.Metadata.Tool != metadata.GoExifModule || preview.Metadata.ToolVersion != metadata.GoExifVersion ||
					preview.Provenance.Format != format || !preview.Provenance.CropMappingKnown {
					t.Fatalf("preview: %+v, %+v, %v", config, preview.Provenance, err)
				}
			}
			after := make([]byte, len(data))
			if _, err := file.ReadAt(after, 0); err != nil || !bytes.Equal(data, after) {
				t.Fatalf("source closed or changed: %v", err)
			}
			if _, err := tools.RenderFile(context.Background(), file, 32, true); err == nil {
				t.Fatal("raster accepted forced sensor decode")
			}
		})
	}
}

func TestDescriptorRejectsInvalidSources(t *testing.T) {
	tools := descriptorTools(t)
	hugePNG := append([]byte(nil), encodedRaster(t, "PNG")...)
	binary.BigEndian.PutUint32(hugePNG[16:20], 32768)
	binary.BigEndian.PutUint32(hugePNG[20:24], 32768)
	binary.BigEndian.PutUint32(hugePNG[29:33], crc32.ChecksumIEEE(hugePNG[12:29]))
	for _, data := range [][]byte{nil, []byte("not an image"), {0xff, 0xd8}, []byte("\x89PNG\r\n\x1a\n"), []byte("II*\x00"), hugePNG} {
		file := descriptorSource(t, data)
		if _, err := tools.ReadFileInfo(context.Background(), file); err == nil {
			t.Fatalf("inspection accepted %x", data)
		}
		if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil {
			t.Fatalf("render accepted %x", data)
		}
	}
	file := descriptorSource(t, nil)
	if err := file.Truncate((512 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.ReadFileInfo(context.Background(), file); err == nil {
		t.Fatal("oversized sparse source accepted")
	}
	if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil {
		t.Fatal("oversized sparse render accepted")
	}
}

func TestDescriptorInfoPreservesMetadataReaderFailure(t *testing.T) {
	for _, format := range []string{"JPEG", "PNG", "TIFF"} {
		file := descriptorSource(t, encodedRaster(t, format))
		tools := descriptorTools(t)
		tools.Metadata.Timeout = -1
		info, err := tools.ReadFileInfo(context.Background(), file)
		if err != nil || info.Format != format || info.Width != 48 || info.Height != 32 ||
			!strings.Contains(info.MetadataError, "invalid EXIF timeout or read budget") {
			t.Fatalf("%s metadata failure lost: %+v, %v", format, info, err)
		}
		if info.Metadata.Orientation != 0 || info.Metadata.Assumed || info.Metadata.Tool != "" || info.Metadata.Tags != nil {
			t.Fatalf("%s metadata failure claimed an EXIF result: %+v", format, info.Metadata)
		}
		if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil || !strings.Contains(err.Error(), "invalid EXIF timeout") {
			t.Fatalf("%s rendering bypassed metadata reader: %v", format, err)
		}
	}
}

func TestDescriptorInfoPreservesCorruptExifFailure(t *testing.T) {
	data := encodedRaster(t, "JPEG")
	segment := append([]byte{0xff, 0xe1, 0, 16}, []byte("Exif\x00\x00II*\x00\xff\xff\xff\xff")...)
	data = append(append(append([]byte{}, data[:2]...), segment...), data[2:]...)
	if pixels, err := jpeg.Decode(bytes.NewReader(data)); err != nil || pixels.Bounds().Dx() != 48 || pixels.Bounds().Dy() != 32 {
		t.Fatalf("corrupt-EXIF fixture must contain valid image pixels: %v", err)
	}
	file := descriptorSource(t, data)
	tools := descriptorTools(t)
	info, err := tools.ReadFileInfo(context.Background(), file)
	if err != nil || info.Format != "JPEG" || info.Width != 48 || info.Height != 32 ||
		!strings.Contains(info.MetadataError, "EXIF first IFD offset is outside metadata") {
		t.Fatalf("corrupt EXIF prevented inspection or lost error detail: %+v, %v", info, err)
	}
	if info.Metadata.Orientation != 0 || info.Metadata.Assumed || info.Metadata.Tool != "" || info.Metadata.Tags != nil {
		t.Fatalf("corrupt EXIF claimed metadata success: %+v", info.Metadata)
	}
	if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil || !strings.Contains(err.Error(), "EXIF first IFD offset is outside metadata") {
		t.Fatalf("render guessed orientation for corrupt EXIF: %v", err)
	}
}

func TestDescriptorSourceMutation(t *testing.T) {
	file := descriptorSource(t, encodedRaster(t, "JPEG"))
	before, err := sourceStat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(before.Size() + 1); err != nil {
		t.Fatal(err)
	}
	if err := sourceUnchanged(file, before); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("mutation not detected: %v", err)
	}
}

func TestDescriptorExifOrientation(t *testing.T) {
	tools := descriptorTools(t)
	for _, format := range []string{"JPEG", "PNG", "TIFF"} {
		data := encodedRaster(t, format)
		if format == "JPEG" || format == "PNG" {
			exif := make([]byte, 26)
			copy(exif, "II*\x00")
			binary.LittleEndian.PutUint32(exif[4:], 8)
			binary.LittleEndian.PutUint16(exif[8:], 1)
			binary.LittleEndian.PutUint16(exif[10:], 0x0112)
			binary.LittleEndian.PutUint16(exif[12:], 3)
			binary.LittleEndian.PutUint32(exif[14:], 1)
			binary.LittleEndian.PutUint16(exif[18:], 6)
			if format == "JPEG" {
				segment := append([]byte{0xff, 0xe1, 0, byte(8 + len(exif))}, []byte("Exif\x00\x00")...)
				segment = append(segment, exif...)
				data = append(append(append([]byte{}, data[:2]...), segment...), data[2:]...)
			} else {
				chunk := make([]byte, 12+len(exif))
				binary.BigEndian.PutUint32(chunk, uint32(len(exif)))
				copy(chunk[4:], "eXIf")
				copy(chunk[8:], exif)
				binary.BigEndian.PutUint32(chunk[8+len(exif):], crc32.ChecksumIEEE(chunk[4:8+len(exif)]))
				data = append(append(append([]byte{}, data[:33]...), chunk...), data[33:]...)
			}
		} else {
			order := binary.LittleEndian
			offset := int(order.Uint32(data[4:8]))
			count := int(order.Uint16(data[offset:]))
			ifd := make([]byte, 2+12*(count+1)+4)
			order.PutUint16(ifd, uint16(count+1))
			copy(ifd[2:], data[offset+2:offset+2+count*12])
			position := 0
			for position < count && order.Uint16(ifd[2+position*12:]) < 0x0112 {
				position++
			}
			copy(ifd[2+(position+1)*12:], ifd[2+position*12:2+count*12])
			entry := ifd[2+position*12 : 2+(position+1)*12]
			clear(entry)
			order.PutUint16(entry, 0x0112)
			order.PutUint16(entry[2:], 3)
			order.PutUint32(entry[4:], 1)
			order.PutUint16(entry[8:], 6)
			order.PutUint32(data[4:8], uint32(len(data)))
			data = append(data, ifd...)
		}
		file := descriptorSource(t, data)
		info, err := tools.ReadFileInfo(context.Background(), file)
		if err != nil || info.Width != 48 || info.Height != 32 || info.Metadata.Orientation != 6 || info.Metadata.Assumed ||
			info.Metadata.Tool != metadata.GoExifModule || info.Metadata.ToolVersion != metadata.GoExifVersion {
			t.Fatalf("%s info: %+v, %v", format, info, err)
		}
		preview, err := tools.RenderFile(context.Background(), file, 32, false)
		if err != nil || preview.Provenance.Width != 21 || preview.Provenance.Height != 32 ||
			preview.Metadata.Orientation != 6 || preview.Metadata.Assumed || preview.Metadata.Tool != metadata.GoExifModule ||
			preview.Provenance.Orientation != 6 || preview.Provenance.OrientationBasis != "EXIF IFD0" {
			t.Fatalf("%s orientation: %+v, %v", format, preview.Provenance, err)
		}
	}
}

func TestDescriptorORFDoesNotSubstitutePixels(t *testing.T) {
	tools := descriptorTools(t)
	file := descriptorSource(t, []byte("IIRO\x08\x00\x00\x00invalid ORF"))
	if _, err := tools.ReadFileInfo(context.Background(), file); err == nil {
		t.Fatal("corrupt ORF inspection succeeded")
	}
	for _, force := range []bool{false, true} {
		preview, err := tools.RenderFile(context.Background(), file, 32, force)
		if err == nil || len(preview.JPEG) != 0 {
			t.Fatalf("corrupt ORF supplied placeholder pixels: %v", err)
		}
	}
}
