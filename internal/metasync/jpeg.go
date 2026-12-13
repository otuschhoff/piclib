package metasync

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
)

var (
	standardXMP = []byte("http://ns.adobe.com/xap/1.0/\x00")
	extendedXMP = []byte("http://ns.adobe.com/xmp/extension/\x00")
)

// PreservationFingerprint covers all bytes except standard XMP APP1 segments:
// marker fill, EXIF/MakerNotes/orientation, ICC, other markers, compressed scan
// bytes and trailing data. Scan includes stuffed bytes and restart markers.
// Hashes are lowercase SHA-256 hex. Counts distinguish empty domains.
type PreservationFingerprint struct {
	NonXMPHash     string `json:"nonXMPHash"`
	NonXMPBytes    int64  `json:"nonXMPBytes"`
	ScanHash       string `json:"scanHash"`
	ScanBytes      int64  `json:"scanBytes"`
	EXIFHash       string `json:"exifHash"`
	ICCProfileHash string `json:"iccProfileHash"`
	EXIFSegments   int    `json:"exifSegments"`
	ICCSegments    int    `json:"iccSegments"`
}

type JPEGReport struct {
	InputHash           string                  `json:"inputHash"`
	OutputHash          string                  `json:"outputHash"`
	InputBytes          int64                   `json:"inputBytes"`
	OutputBytes         int64                   `json:"outputBytes"`
	Before              PreservationFingerprint `json:"before"`
	After               PreservationFingerprint `json:"after"`
	NonXMPUnchanged     bool                    `json:"nonXMPUnchanged"`
	HadXMP              bool                    `json:"hadXMP"`
	LegacyEXIFMayDiffer bool                    `json:"legacyEXIFMayDiffer"`
}

// JPEGInspection is suitable for conflict review. Metadata contains only owned
// XMP values, never legacy EXIF values or inferred/decoded image information.
type JPEGInspection struct {
	Fingerprint PreservationFingerprint `json:"fingerprint"`
	Hash        string                  `json:"hash"`
	Bytes       int64                   `json:"bytes"`
	HasXMP      bool                    `json:"hasXMP"`
	Metadata    Metadata                `json:"metadata"`
}

func digest(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

type countedReader struct {
	ctx   context.Context
	r     io.Reader
	h     hash.Hash
	n     int64
	empty int
}

func (r *countedReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	left := MaxJPEGBytes - r.n
	if int64(len(b)) > left+1 {
		b = b[:int(left+1)]
	}
	n, err := r.r.Read(b)
	if n < 0 || n > len(b) {
		return 0, errors.New("invalid reader count")
	}
	if r.n+int64(n) > MaxJPEGBytes {
		return 0, ErrLimit
	}
	if n == 0 && err == nil {
		r.empty++
		if r.empty >= 100 {
			return 0, io.ErrNoProgress
		}
	} else {
		r.empty = 0
	}
	r.n += int64(n)
	r.h.Write(b[:n])
	return n, err
}

type fingerprints struct {
	all, scan, exif, icc hash.Hash
	f                    PreservationFingerprint
}

func newFingerprints() fingerprints {
	return fingerprints{all: sha256.New(), scan: sha256.New(), exif: sha256.New(), icc: sha256.New()}
}

func (f *fingerprints) add(b []byte, scan bool) {
	f.all.Write(b)
	f.f.NonXMPBytes += int64(len(b))
	if scan {
		f.scan.Write(b)
		f.f.ScanBytes += int64(len(b))
	}
}

func (f *fingerprints) segment(b []byte, code byte) {
	f.add(b, false)
	if code == 0xe1 && bytes.HasPrefix(b[4:], []byte("Exif\x00\x00")) {
		f.exif.Write(b)
		f.f.EXIFSegments++
	}
	if code == 0xe2 && bytes.HasPrefix(b[4:], []byte("ICC_PROFILE\x00")) {
		f.icc.Write(b)
		f.f.ICCSegments++
	}
}

func (f *fingerprints) finish() PreservationFingerprint {
	v := f.f
	v.NonXMPHash = digest(f.all)
	v.ScanHash = digest(f.scan)
	v.EXIFHash = digest(f.exif)
	v.ICCProfileHash = digest(f.icc)
	return v
}

type jpegStream struct {
	ctx                        context.Context
	r                          *bufio.Reader
	input                      *countedReader
	w                          io.Writer
	outputHash                 hash.Hash
	outputBytes                int64
	before, after              fingerprints
	patch                      *Metadata
	metadata                   Metadata
	seenXMP, injected, sawScan bool
}

func (s *jpegStream) write(b []byte) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.outputBytes+int64(len(b)) > MaxJPEGBytes {
		return ErrLimit
	}
	n, err := s.w.Write(b)
	if n < 0 || n > len(b) {
		return errors.New("invalid writer count")
	}
	s.outputHash.Write(b[:n])
	s.outputBytes += int64(n)
	if err != nil {
		return err
	}
	if n != len(b) {
		return io.ErrShortWrite
	}
	return nil
}

func (s *jpegStream) common(b []byte, scan bool) error {
	s.before.add(b, scan)
	if err := s.write(b); err != nil {
		return err
	}
	s.after.add(b, scan)
	return nil
}

func (s *jpegStream) fill(n int64, scan bool) error {
	if n == 0 {
		return nil
	}
	b := bytes.Repeat([]byte{0xff}, 4096)
	for n > 0 {
		size := int64(len(b))
		if n < size {
			size = n
		}
		if err := s.common(b[:int(size)], scan); err != nil {
			return err
		}
		n -= size
	}
	return nil
}

func (s *jpegStream) byte() (byte, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.ReadByte()
}

// marker reads a marker code after its first FF byte, retaining arbitrary fill.
func (s *jpegStream) marker() (byte, int64, error) {
	n := int64(1)
	for {
		b, err := s.byte()
		if err != nil {
			return 0, n, err
		}
		if b != 0xff {
			return b, n, nil
		}
		n++
	}
}

func (s *jpegStream) entropy() (byte, error) {
	for {
		b, err := s.r.ReadSlice(0xff)
		if errors.Is(err, bufio.ErrBufferFull) {
			if e := s.common(b, true); e != nil {
				return 0, e
			}
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("truncated JPEG scan: %w", err)
		}
		if e := s.common(b[:len(b)-1], true); e != nil {
			return 0, e
		}
		code, fill, err := s.marker()
		if err != nil {
			return 0, err
		}
		if code == 0 || code == 1 || code >= 0xd0 && code <= 0xd7 {
			if e := s.fill(fill, true); e != nil {
				return 0, e
			}
			if e := s.common([]byte{code}, true); e != nil {
				return 0, e
			}
			continue
		}
		if err := s.fill(fill-1, false); err != nil {
			return 0, err
		}
		return code, nil
	}
}

func (s *jpegStream) emitPacket(packet []byte) error {
	payloadSize := len(standardXMP) + len(packet)
	if payloadSize > 65533 {
		return fmt.Errorf("%w: standard JPEG XMP exceeds APP1 capacity", ErrLimit)
	}
	b := make([]byte, 4, 4+payloadSize)
	b[0] = 0xff
	b[1] = 0xe1
	binary.BigEndian.PutUint16(b[2:], uint16(payloadSize+2))
	b = append(b, standardXMP...)
	b = append(b, packet...)
	return s.write(b)
}

func (s *jpegStream) run() error {
	var soi [2]byte
	if _, err := io.ReadFull(s.r, soi[:]); err != nil {
		return err
	}
	if soi != [2]byte{0xff, 0xd8} {
		return errors.New("not a JPEG SOI container")
	}
	if err := s.common(soi[:], false); err != nil {
		return err
	}
	inScan := false
	for markers := 0; ; markers++ {
		if markers >= MaxXMLTokens {
			return ErrLimit
		}
		var code byte
		var err error
		if inScan {
			code, err = s.entropy()
		} else {
			var b byte
			b, err = s.byte()
			if err == nil && b != 0xff {
				return errors.New("expected JPEG marker")
			}
			if err == nil {
				var fill int64
				code, fill, err = s.marker()
				if err == nil {
					err = s.fill(fill-1, false)
				}
			}
		}
		if err != nil {
			return err
		}
		inScan = false
		switch {
		case code == 0xd9:
			if !s.sawScan {
				return errors.New("JPEG has no scan")
			}
			if err := s.common([]byte{0xff, code}, false); err != nil {
				return err
			}
			buf := make([]byte, 32<<10)
			for {
				n, err := s.r.Read(buf)
				if n > 0 {
					if e := s.common(buf[:n], false); e != nil {
						return e
					}
				}
				if err == io.EOF {
					return s.ctx.Err()
				}
				if err != nil {
					return err
				}
			}
		case code == 0 || code == 0xd8 || code >= 0xd0 && code <= 0xd7:
			return errors.New("unexpected standalone JPEG marker")
		case code == 1:
			if err := s.common([]byte{0xff, code}, false); err != nil {
				return err
			}
			continue
		}
		var sizeBytes [2]byte
		if _, err := io.ReadFull(s.r, sizeBytes[:]); err != nil {
			return err
		}
		size := int(binary.BigEndian.Uint16(sizeBytes[:]))
		if size < 2 {
			return errors.New("invalid JPEG segment length")
		}
		b := make([]byte, size+2)
		b[0] = 0xff
		b[1] = code
		copy(b[2:], sizeBytes[:])
		if _, err := io.ReadFull(s.r, b[4:]); err != nil {
			return err
		}
		payload := b[4:]
		if code == 0xe1 && bytes.HasPrefix(payload, extendedXMP) {
			return unsupported("extended JPEG XMP")
		}
		if code == 0xe1 && bytes.HasPrefix(payload, standardXMP) {
			if s.seenXMP {
				return unsupported("multiple JPEG XMP packets")
			}
			if s.injected {
				return unsupported("XMP after the first JPEG scan")
			}
			packet := payload[len(standardXMP):]
			m, err := ParseXMP(packet)
			if err != nil {
				return err
			}
			s.metadata = m
			s.seenXMP = true
			if s.patch != nil && (s.patch.hasValues() || len(s.patch.Clear) > 0) {
				packet, err = MergeXMP(packet, *s.patch)
				if err != nil {
					return err
				}
				if err := s.emitPacket(packet); err != nil {
					return err
				}
			} else if err := s.write(b); err != nil {
				return err
			}
			continue
		}
		if code == 0xda {
			if !s.seenXMP && !s.injected && s.patch != nil && s.patch.hasValues() {
				packet, err := MergeXMP(nil, *s.patch)
				if err != nil {
					return err
				}
				if err := s.emitPacket(packet); err != nil {
					return err
				}
				s.injected = true
			}
			inScan = true
			s.sawScan = true
		}
		if code == 0xdc && s.sawScan {
			inScan = true
		}
		s.before.segment(b, code)
		if err := s.write(b); err != nil {
			return err
		}
		s.after.segment(b, code)
	}
}

func streamJPEG(ctx context.Context, r io.Reader, w io.Writer, patch *Metadata) (JPEGReport, Metadata, error) {
	var report JPEGReport
	if ctx == nil || r == nil || w == nil {
		return report, Metadata{}, errors.New("nil context, reader or writer")
	}
	if patch != nil {
		if err := patch.validate(); err != nil {
			return report, Metadata{}, err
		}
	}
	input := &countedReader{ctx: ctx, r: r, h: sha256.New()}
	s := &jpegStream{ctx: ctx, r: bufio.NewReaderSize(input, 32<<10), input: input, w: w, outputHash: sha256.New(), before: newFingerprints(), after: newFingerprints(), patch: patch}
	err := s.run()
	report.InputHash = digest(input.h)
	report.InputBytes = input.n
	report.OutputHash = digest(s.outputHash)
	report.OutputBytes = s.outputBytes
	report.Before = s.before.finish()
	report.After = s.after.finish()
	report.HadXMP = s.seenXMP
	if err != nil {
		return report, s.metadata, err
	}
	report.NonXMPUnchanged = report.Before == report.After
	report.LegacyEXIFMayDiffer = report.Before.EXIFSegments > 0 && patch != nil && (patch.hasValues() || len(patch.Clear) > 0)
	if !report.NonXMPUnchanged {
		return report, s.metadata, errors.New("internal JPEG preservation failure")
	}
	return report, s.metadata, ctx.Err()
}

// InspectJPEG streams a bounded JPEG and parses its owned XMP fields for
// conflict review without decoding or modifying any image bytes.
func InspectJPEG(ctx context.Context, r io.Reader) (JPEGInspection, error) {
	report, m, err := streamJPEG(ctx, r, io.Discard, nil)
	if err != nil {
		return JPEGInspection{}, err
	}
	return JPEGInspection{Fingerprint: report.Before, Hash: report.InputHash, Bytes: report.InputBytes, HasXMP: report.HadXMP, Metadata: m}, nil
}

func FingerprintJPEG(ctx context.Context, r io.Reader) (PreservationFingerprint, error) {
	v, err := InspectJPEG(ctx, r)
	return v.Fingerprint, err
}

// VerifyJPEGPreservation verifies a reopened staged destination. File identity,
// revision guards, durability and journal publication belong to the caller.
func VerifyJPEGPreservation(ctx context.Context, r io.Reader, want PreservationFingerprint) error {
	got, err := FingerprintJPEG(ctx, r)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("JPEG non-XMP preservation fingerprint mismatch")
	}
	return nil
}

// RewriteJPEG streams at most MaxJPEGBytes without decoding/recompression.
// EXIF (including MakerNote/orientation) and ICC remain byte-for-byte unchanged;
// legacy EXIF values may therefore differ from newly written XMP values.
// Memory is bounded independently of image size. Only a journaled staging
// destination is safe: validation, I/O errors or cancellation can leave partial
// output, which MUST be discarded on any error. Never supply the source writer.
//
// A missing packet is inserted immediately before the first SOS; XMP discovered
// later during an inserting rewrite is rejected. Extended and multiple packets
// are always rejected. Empty patches do not insert absent XMP.
func RewriteJPEG(ctx context.Context, r io.Reader, w io.Writer, m Metadata) (JPEGReport, error) {
	report, _, err := streamJPEG(ctx, r, w, &m)
	return report, err
}
