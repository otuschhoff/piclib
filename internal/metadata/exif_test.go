package metadata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"piclib/internal/testutil"
)

func extract(file *os.File) (Result, error) {
	return (Reader{}).ReadFile(context.Background(), file)
}

func sourceFile(t *testing.T, data []byte) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(path, data, 0o444); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func orientationTIFF(order binary.ByteOrder, orientations ...uint16) []byte {
	data := make([]byte, 8+2+12*len(orientations)+4)
	copy(data, "II")
	if order == binary.BigEndian {
		copy(data, "MM")
	}
	order.PutUint16(data[2:4], 42)
	order.PutUint32(data[4:8], 8)
	order.PutUint16(data[8:10], uint16(len(orientations)))
	for i, orientation := range orientations {
		entry := data[10+i*12:]
		order.PutUint16(entry[:2], 0x0112)
		order.PutUint16(entry[2:4], 3)
		order.PutUint32(entry[4:8], 1)
		order.PutUint16(entry[8:10], orientation)
	}
	return data
}

func TestTIFFAndOlympusHeaders(t *testing.T) {
	for _, signature := range []string{"II*\x00", "MM\x00*", "IIRO", "IIRS", "MMOR", "MMSR"} {
		t.Run(signature, func(t *testing.T) {
			var order binary.ByteOrder = binary.LittleEndian
			if signature[:2] == "MM" {
				order = binary.BigEndian
			}
			data := orientationTIFF(order, 6)
			copy(data, signature)
			file := sourceFile(t, data)
			result, err := extract(file)
			if err != nil || !result.Present || result.Assumed || result.Orientation != 6 {
				t.Fatalf("header %q: %+v, %v", signature, result, err)
			}
			after, err := os.ReadFile(file.Name())
			if err != nil || !bytes.Equal(data, after) {
				t.Fatal("EXIF normalization changed the source")
			}
		})
	}
}

func TestJPEGMetadataInProcess(t *testing.T) {
	for orientation := uint16(1); orientation <= 8; orientation++ {
		path := testutil.SyntheticJPEG(t, orientation)
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		renamed := path + ".renamed"
		if err := os.Rename(path, renamed); err != nil {
			t.Fatal(err)
		}
		result, err := (Reader{}).ReadFile(context.Background(), file)
		if err != nil || result.Tool != GoExifModule ||
			result.ToolVersion != GoExifVersion || result.Orientation != int(orientation) || !result.Present {
			t.Fatalf("EXIF result: %+v, %v", result, err)
		}
		if err := testutil.VerifySHA256(renamed, fmt.Sprintf("%x", sha256.Sum256(before))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAbsentExifAndDuplicateTags(t *testing.T) {
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	result, err := extract(sourceFile(t, jpegData.Bytes()))
	if err != nil || result.Present || !result.Assumed || result.Orientation != 1 || len(result.Warnings) < 2 {
		t.Fatalf("missing EXIF must be explicit, not an extraction failure: %+v, %v", result, err)
	}
	result, err = extract(sourceFile(t, orientationTIFF(binary.LittleEndian, 6, 6)))
	if err != nil || result.Tags["IFD0:Orientation#2"] == nil {
		t.Fatalf("duplicate IFD tags were overwritten: %+v, %v", result, err)
	}
}

func TestInvalidMetadataIsNotMissingExif(t *testing.T) {
	badOffset := orientationTIFF(binary.LittleEndian, 6)
	binary.LittleEndian.PutUint32(badOffset[4:8], 0xffffffff)
	badType := orientationTIFF(binary.LittleEndian, 6)
	binary.LittleEndian.PutUint16(badType[12:14], 0xffff)
	huge := orientationTIFF(binary.LittleEndian, 6)
	binary.LittleEndian.PutUint16(huge[10:12], 0x010e)
	binary.LittleEndian.PutUint16(huge[12:14], 2)
	binary.LittleEndian.PutUint32(huge[14:18], 0xffffffff)
	for _, data := range [][]byte{
		{}, []byte("not an image"), []byte("II"),
		badOffset, badType, huge,
		orientationTIFF(binary.LittleEndian, 0),
		orientationTIFF(binary.LittleEndian, 9),
		orientationTIFF(binary.LittleEndian, 6, 8),
		{0xff, 0xd8, 0xff, 0xe1, 0, 20, 'E', 'x', 'i', 'f', 0, 0},
		{0xff, 0xd8, 0xff, 0xe1, 0, 8, 'E', 'x', 'i', 'f', 0, 0},
	} {
		if _, err := extract(sourceFile(t, data)); err == nil {
			t.Fatalf("malformed metadata appeared successful: %x", data)
		}
	}
}

func TestNestedExifDateAndRational(t *testing.T) {
	data := make([]byte, 96)
	copy(data, orientationTIFF(binary.LittleEndian, 6, 6))
	order := binary.LittleEndian
	order.PutUint16(data[22:24], 0x8769)
	order.PutUint16(data[24:26], 4)
	order.PutUint32(data[30:34], 38)
	order.PutUint16(data[38:40], 2)
	order.PutUint16(data[40:42], 0x9003)
	order.PutUint16(data[42:44], 2)
	order.PutUint32(data[44:48], 20)
	order.PutUint32(data[48:52], 68)
	order.PutUint16(data[52:54], 0x829a)
	order.PutUint16(data[54:56], 5)
	order.PutUint32(data[56:60], 1)
	order.PutUint32(data[60:64], 88)
	copy(data[68:88], "2020:01:02 03:04:05\x00")
	order.PutUint32(data[88:92], 1)
	order.PutUint32(data[92:96], 125)
	result, err := extract(sourceFile(t, data))
	if err != nil {
		t.Fatal(err)
	}
	var date string
	if err := json.Unmarshal(result.Tags["IFD0/Exif:DateTimeOriginal"], &date); err != nil || date != "2020:01:02 03:04:05" {
		t.Fatalf("nested EXIF date lost: %q, %v", date, err)
	}
	var exposure []struct{ Numerator, Denominator uint32 }
	if err := json.Unmarshal(result.Tags["IFD0/Exif:ExposureTime"], &exposure); err != nil ||
		len(exposure) != 1 || exposure[0].Numerator != 1 || exposure[0].Denominator != 125 {
		t.Fatalf("EXIF rational was flattened or lost: %+v, %v", exposure, err)
	}
}
