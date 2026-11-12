package apple

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Reject damaged/truncated WALs rather than letting SQLite silently ignore them.
func validateWAL(ctx context.Context, main, path string) (result error) {
	wal, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, wal.Close()) }()
	info, err := wal.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	header := make([]byte, 32)
	if _, err := io.ReadFull(wal, header); err != nil {
		return fmt.Errorf("truncated WAL header: %w", err)
	}
	magic := binary.BigEndian.Uint32(header)
	pageSize := int(binary.BigEndian.Uint32(header[8:]))
	if (magic != 0x377f0682 && magic != 0x377f0683) || binary.BigEndian.Uint32(header[4:]) != 3007000 || pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
		return fmt.Errorf("unsupported WAL header; obtain a consistent closed package copy")
	}
	dbHeader := make([]byte, 100)
	db, err := os.Open(main)
	if err != nil {
		return err
	}
	_, readErr := io.ReadFull(db, dbHeader)
	if err := errors.Join(readErr, db.Close()); err != nil {
		return err
	}
	if dbHeader[18] != 2 || dbHeader[19] != 2 {
		return fmt.Errorf("catalog does not declare WAL mode; cannot safely pair the supplied WAL")
	}
	dbPageSize := int(binary.BigEndian.Uint16(dbHeader[16:]))
	if dbPageSize == 1 {
		dbPageSize = 65536
	}
	if pageSize != dbPageSize || (info.Size()-32)%int64(24+pageSize) != 0 {
		return fmt.Errorf("WAL page size/length mismatch; copy the complete closed catalog and WAL")
	}
	var order binary.ByteOrder = binary.LittleEndian
	if magic&1 != 0 {
		order = binary.BigEndian
	}
	checksum := func(data []byte, a, b uint32) (uint32, uint32) {
		for i := 0; i < len(data); i += 8 {
			a += order.Uint32(data[i:]) + b
			b += order.Uint32(data[i+4:]) + a
		}
		return a, b
	}
	a, b := checksum(header[:24], 0, 0)
	if a != binary.BigEndian.Uint32(header[24:]) || b != binary.BigEndian.Uint32(header[28:]) {
		return fmt.Errorf("WAL header checksum mismatch")
	}
	frame := make([]byte, 24+pageSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := io.ReadFull(wal, frame)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("truncated WAL frame: %w", err)
		}
		if binary.BigEndian.Uint32(frame) == 0 || !bytes.Equal(frame[8:16], header[16:24]) {
			return fmt.Errorf("invalid WAL frame page/salt")
		}
		a, b = checksum(frame[:8], a, b)
		a, b = checksum(frame[24:], a, b)
		if a != binary.BigEndian.Uint32(frame[16:]) || b != binary.BigEndian.Uint32(frame[20:]) {
			return fmt.Errorf("WAL frame checksum mismatch")
		}
	}
	return nil
}
