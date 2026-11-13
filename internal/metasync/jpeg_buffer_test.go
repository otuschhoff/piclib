package metasync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// An independent buffered test parser supports direct byte comparisons against
// the production streaming adapter. It is not compiled into the application.
type jpegPart struct {
	start, end   int
	marker       byte
	payloadStart int
	scan, xmp    bool
}
type jpegContainer struct {
	data     []byte
	parts    []jpegPart
	packet   []byte
	xmpIndex int
}

func hashHex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func parseJPEG(ctx context.Context, data []byte) (*jpegContainer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return nil, errors.New("not JPEG")
	}
	j := &jpegContainer{data: data, xmpIndex: -1, parts: []jpegPart{{start: 0, end: 2, marker: 0xd8}}}
	pos := 2
	inScan := false
	for pos < len(data) {
		if inScan {
			start := pos
			for pos < len(data) {
				if data[pos] != 0xff {
					pos++
					continue
				}
				mark := pos
				for pos < len(data) && data[pos] == 0xff {
					pos++
				}
				if pos == len(data) {
					return nil, errors.New("truncated marker")
				}
				code := data[pos]
				if code == 0 || code == 1 || code >= 0xd0 && code <= 0xd7 {
					pos++
					continue
				}
				pos = mark
				break
			}
			if pos > start {
				j.parts = append(j.parts, jpegPart{start: start, end: pos, scan: true})
			}
			inScan = false
			if pos == len(data) {
				return nil, errors.New("missing EOI")
			}
		}
		start := pos
		if data[pos] != 0xff {
			return nil, errors.New("expected marker")
		}
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos == len(data) {
			return nil, errors.New("truncated marker")
		}
		code := data[pos]
		pos++
		if code == 0xd9 {
			j.parts = append(j.parts, jpegPart{start: start, end: len(data), marker: code})
			return j, nil
		}
		if code == 1 {
			j.parts = append(j.parts, jpegPart{start: start, end: pos, marker: code})
			continue
		}
		if pos+2 > len(data) {
			return nil, errors.New("truncated length")
		}
		size := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if size < 2 || size > len(data)-pos {
			return nil, errors.New("invalid length")
		}
		p := jpegPart{start: start, end: pos + size, marker: code, payloadStart: pos + 2}
		if code == 0xe1 && bytes.HasPrefix(data[p.payloadStart:p.end], standardXMP) {
			if j.xmpIndex >= 0 {
				return nil, errors.New("duplicate packet")
			}
			j.packet = data[p.payloadStart+len(standardXMP) : p.end]
			j.xmpIndex = len(j.parts)
			p.xmp = true
		}
		j.parts = append(j.parts, p)
		pos = p.end
		if code == 0xda || code == 0xdc {
			inScan = true
		}
	}
	return nil, errors.New("missing EOI")
}
