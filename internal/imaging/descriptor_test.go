package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/tiff"

	"piclib/internal/metadata"
	"piclib/internal/worker"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == "v1" {
		file := os.NewFile(3, "source")
		var magic [4]byte
		if _, err := io.ReadFull(file, magic[:]); err != nil || string(magic[:]) != "IIRO" {
			os.Exit(3)
		}
		info := NativeInfo{Protocol: 1, LibRaw: "0.22.0", ActiveWidth: 48, ActiveHeight: 32, RawWidth: 48, RawHeight: 32}
		var payload []byte
		if os.Args[2] != "identify" {
			info.Kind, info.Width, info.Height = "rgb8", 48, 32
			payload = make([]byte, 48*32*3)
			info.Length = len(payload)
		}
		if err := json.NewEncoder(os.Stdout).Encode(info); err != nil {
			os.Exit(4)
		}
		if _, err := os.Stdout.Write(payload); err != nil {
			os.Exit(5)
		}
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == metadata.WorkerArgument {
		file := os.NewFile(3, "source")
		if offset, err := file.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
			os.Exit(6)
		}
		if err := metadata.RunWorker(file, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		info, err := file.Stat()
		if err == nil && info.Size() >= 13 {
			var tail [13]byte
			if _, err := file.ReadAt(tail[:], info.Size()-13); err == nil && string(tail[:]) == "MUTATE_SOURCE" {
				if err := file.Truncate(info.Size() + 1); err != nil {
					os.Exit(2)
				}
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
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
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	supervisor := worker.New()
	return &Tools{Supervisor: supervisor, Metadata: metadata.Reader{Executable: executable, Supervisor: supervisor}}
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
		tools := &Tools{}
		info, err := tools.ReadFileInfo(context.Background(), file)
		if err != nil || info.Format != format || info.Width != 48 || info.Height != 32 ||
			!strings.Contains(info.MetadataError, "go-exif requires an absolute Piclib executable and supervisor") {
			t.Fatalf("%s metadata failure lost: %+v, %v", format, info, err)
		}
		if info.Metadata.Orientation != 0 || info.Metadata.Assumed || info.Metadata.Tool != "" || info.Metadata.Tags != nil {
			t.Fatalf("%s metadata failure claimed an EXIF result: %+v", format, info.Metadata)
		}
		if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil || !strings.Contains(err.Error(), "go-exif requires") {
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
	tools := descriptorTools(t)
	for _, render := range []bool{false, true} {
		file := descriptorSource(t, append(encodedRaster(t, "JPEG"), []byte("MUTATE_SOURCE")...))
		var err error
		if render {
			_, err = tools.RenderFile(context.Background(), file, 32, false)
		} else {
			_, err = tools.ReadFileInfo(context.Background(), file)
		}
		if err == nil || !strings.Contains(err.Error(), "source changed") {
			t.Fatalf("mutation not detected (render=%v): %v", render, err)
		}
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

func TestDescriptorORFUsesExistingWorkers(t *testing.T) {
	tools := descriptorTools(t)
	data := encodedRaster(t, "TIFF")
	copy(data, "IIRO")
	file := descriptorSource(t, data)
	directory, err := filepath.Abs(filepath.Dir(file.Name()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tools.Metadata.Executable, filepath.Join(directory, "piclib-raw-worker")); err != nil {
		t.Fatal(err)
	}
	tools.Directory = directory
	for range 2 {
		file.Seek(0, io.SeekEnd)
		info, err := tools.ReadFileInfo(context.Background(), file)
		if err != nil || info.Format != "ORF" || info.Width != 48 || info.Height != 32 {
			t.Fatalf("ORF info: %+v, %v", info, err)
		}
		for _, force := range []bool{false, true} {
			file.Seek(0, io.SeekEnd)
			preview, err := tools.RenderFile(context.Background(), file, 32, force)
			method := "embedded"
			if force {
				method = "decoded"
			}
			if err != nil || preview.Provenance.Format != "RAW" || preview.Provenance.Method != method {
				t.Fatalf("ORF render: %+v, %v", preview.Provenance, err)
			}
		}
	}
	tools.Metadata = metadata.Reader{}
	info, err := tools.ReadFileInfo(context.Background(), file)
	if err != nil || info.Format != "ORF" || info.Width != 48 || info.Height != 32 ||
		!strings.Contains(info.MetadataError, "go-exif requires an absolute Piclib executable and supervisor") {
		t.Fatalf("ORF metadata failure lost: %+v, %v", info, err)
	}
	if info.Metadata.Orientation != 0 || info.Metadata.Assumed || info.Metadata.Tool != "" || info.Metadata.Tags != nil {
		t.Fatalf("ORF metadata failure claimed an EXIF result: %+v", info.Metadata)
	}
	if _, err := tools.RenderFile(context.Background(), file, 32, false); err == nil || !strings.Contains(err.Error(), "go-exif requires") {
		t.Fatalf("ORF rendering bypassed metadata reader: %v", err)
	}
}
