package imaging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	libraw "github.com/otuschhoff/libraw-go"
)

func TestRAWProtocolRejectsMalformedResponses(t *testing.T) {
	base := RawInfo{Protocol: 2, Decoder: RawModule, DecoderVersion: RawVersion}
	for _, modify := range []func(*RawInfo){
		func(i *RawInfo) { i.Protocol = 1 },
		func(i *RawInfo) { i.Decoder = "LibRaw" },
		func(i *RawInfo) { i.DecoderVersion = "unreviewed" },
		func(i *RawInfo) { i.Length = 1 },
		func(i *RawInfo) { i.Code = "raw_unsupported" },
		func(i *RawInfo) { i.ErrorMessage = "failure" },
	} {
		info := base
		modify(&info)
		header, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := decodeRAWResponse(append(header, '\n')); err == nil {
			t.Fatalf("invalid worker reply accepted: %s", header)
		}
	}
	header, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{header, []byte(strings.Repeat("x", (16<<10)+1) + "\n"), append(append(bytes.Clone(header), []byte(" false")...), '\n'), []byte("{\"unknown\":1}\n")} {
		if _, _, err := decodeRAWResponse(data); err == nil {
			t.Fatal("malformed protocol accepted")
		}
	}
	if _, _, err := decodeRAWResponse(append(header, '\n')); err != nil {
		t.Fatalf("valid identification header rejected: %v", err)
	}
}

func TestRAWWorkerErrorClassification(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{libraw.ErrNotORF, "not_orf"}, {libraw.ErrUnsupported, "raw_unsupported"},
		{libraw.ErrCorrupt, "raw_corrupt"}, {libraw.ErrTruncated, "raw_truncated"},
		{libraw.ErrLimitExceeded, "raw_limit"}, {libraw.ErrCalibrationUnavailable, "raw_calibration_unavailable"},
		{libraw.ErrNoPreview, "no_thumbnail"}, {libraw.ErrInvalidOptions, "raw_invalid_options"},
		{io.ErrUnexpectedEOF, "raw_io_error"},
	} {
		var failure *DecodeError
		if !errors.As(rawFailure(test.err), &failure) || failure.Code != test.code || failure.Message == "" {
			t.Fatalf("unclassified error %v: %+v", test.err, failure)
		}
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if !errors.Is(rawFailure(err), err) {
			t.Fatalf("lost cancellation: %v", err)
		}
	}
}

func TestRAWWorkerRejectsUnsupportedInputWithoutPixels(t *testing.T) {
	file := descriptorSource(t, []byte("this is not an ORF image"))
	for _, operation := range []string{"identify", "thumb", "decode"} {
		var output bytes.Buffer
		if err := RunRAWWorker(context.Background(), file, operation, &output); err != nil {
			t.Fatal(err)
		}
		header, payload, ok := bytes.Cut(output.Bytes(), []byte{'\n'})
		var info RawInfo
		if !ok || len(payload) != 0 || json.Unmarshal(header, &info) != nil || info.Protocol != 2 || info.Decoder != RawModule || info.DecoderVersion != RawVersion || info.Code != "not_orf" || info.ErrorMessage == "" || info.Length != 0 {
			t.Fatalf("invalid failure protocol for %s: %s", operation, output.Bytes())
		}
	}
	var output bytes.Buffer
	if err := RunRAWWorker(context.Background(), file, "other", &output); err == nil || output.Len() != 0 {
		t.Fatal("unknown operation accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunRAWWorker(ctx, file, "identify", &output); !errors.Is(err, context.Canceled) || output.Len() != 0 {
		t.Fatalf("cancelled worker produced a result: %v", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil || string(data) != "this is not an ORF image" {
		t.Fatal("worker modified source")
	}
}

func TestRAWWorkerRejectsOversizeInputBeforeReading(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "oversize.orf")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate((512 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := RunRAWWorker(context.Background(), file, "identify", &output); err == nil || output.Len() != 0 {
		t.Fatal("oversize source accepted")
	}
}
