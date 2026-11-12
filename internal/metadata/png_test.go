package metadata

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPNGExifRejectsCorruptCRCAndUnboundedChunks(t *testing.T) {
	for _, test := range []struct {
		name    string
		length  uint32
		payload []byte
		crc     uint32
		want    string
	}{
		{"crc", 8, []byte("II*\x00\x08\x00\x00\x00"), 0, "CRC"},
		{"bounds", 0xffffffff, nil, 0, "exceeds source"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var data bytes.Buffer
			data.WriteString("\x89PNG\r\n\x1a\n")
			binary.Write(&data, binary.BigEndian, test.length)
			data.WriteString("eXIf")
			data.Write(test.payload)
			binary.Write(&data, binary.BigEndian, test.crc)
			path := filepath.Join(t.TempDir(), "image.png")
			if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			_, _, err = pngExif(file, int64(data.Len()))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("bad chunk accepted: %v", err)
			}
		})
	}
	payload := []byte("II*\x00\x08\x00\x00\x00")
	var data bytes.Buffer
	data.WriteString("\x89PNG\r\n\x1a\n")
	binary.Write(&data, binary.BigEndian, uint32(len(payload)))
	data.WriteString("eXIf")
	data.Write(payload)
	binary.Write(&data, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("eXIf"), payload...)))
	path := filepath.Join(t.TempDir(), "valid.png")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	section, present, err := pngExif(file, int64(data.Len()))
	if err != nil || !present || section.Size() != 8 {
		t.Fatalf("valid bounded EXIF rejected: %v %v", present, err)
	}
}
