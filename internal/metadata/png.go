package metadata

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

func pngExif(file *os.File, size int64) (*io.SectionReader, bool, error) {
	var magic [8]byte
	if _, err := file.ReadAt(magic[:], 0); err != nil {
		return nil, false, err
	}
	if string(magic[:]) != "\x89PNG\r\n\x1a\n" {
		return nil, false, fmt.Errorf("invalid PNG signature")
	}
	offset := int64(8)
	for range 4096 {
		var header [8]byte
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return nil, false, err
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if length > size-offset-12 {
			return nil, false, fmt.Errorf("PNG chunk exceeds source")
		}
		if kind == "eXIf" {
			if length < 8 || length > 16<<20 {
				return nil, false, fmt.Errorf("PNG EXIF exceeds metadata budget")
			}
			crc := crc32.NewIEEE()
			if _, err := io.Copy(crc, io.NewSectionReader(file, offset+4, length+4)); err != nil {
				return nil, false, err
			}
			var encoded [4]byte
			if _, err := file.ReadAt(encoded[:], offset+8+length); err != nil {
				return nil, false, err
			}
			if binary.BigEndian.Uint32(encoded[:]) != crc.Sum32() {
				return nil, false, fmt.Errorf("invalid PNG EXIF CRC")
			}
			return io.NewSectionReader(file, offset+8, length), true, nil
		}
		if kind == "IEND" {
			return nil, false, nil
		}
		offset += length + 12
	}
	return nil, false, fmt.Errorf("PNG metadata exceeds 4096 chunks")
}
