package imaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	libraw "github.com/otuschhoff/libraw-go"
)

const (
	RawModule         = "github.com/otuschhoff/libraw-go"
	RawVersion        = "v0.0.0-20261112145508-48b2632c522e"
	RawWorkerArgument = "--internal-orf-worker"
)

func rawFailure(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	code := "raw_io_error"
	for _, kind := range []struct {
		err  error
		code string
	}{
		{libraw.ErrNotORF, "not_orf"}, {libraw.ErrUnsupported, "raw_unsupported"},
		{libraw.ErrCorrupt, "raw_corrupt"}, {libraw.ErrTruncated, "raw_truncated"},
		{libraw.ErrLimitExceeded, "raw_limit"}, {libraw.ErrCalibrationUnavailable, "raw_calibration_unavailable"},
		{libraw.ErrNoPreview, "no_thumbnail"}, {libraw.ErrInvalidOptions, "raw_invalid_options"},
	} {
		if errors.Is(err, kind.err) {
			code = kind.code
			break
		}
	}
	return &DecodeError{Code: code, Message: err.Error()}
}

func rawOperation(ctx context.Context, file *os.File, operation string) (info RawInfo, payload []byte, result error) {
	info = RawInfo{Protocol: 2, Decoder: RawModule, DecoderVersion: RawVersion}
	if err := ctx.Err(); err != nil {
		return info, nil, err
	}
	before, err := sourceStat(file)
	if err != nil {
		return info, nil, err
	}
	limits := libraw.Limits{InputBytes: 512 << 20, Pixels: MaxPixels, Dimension: 32768, MetadataBytes: 16 << 20, PreviewBytes: 64 << 20, WorkingBytes: 256 << 20}
	raw, err := libraw.Open(contextInput{ctx, io.NewSectionReader(file, 0, before.Size())}, before.Size(), libraw.OpenOptions{Limits: limits})
	if err != nil {
		return info, nil, rawFailure(err)
	}
	m := raw.Metadata()
	info.Make, info.Model = m.NormalizedMake, m.NormalizedModel
	info.RawWidth, info.RawHeight = m.Geometry.Width, m.Geometry.Height
	info.Capabilities, info.Diagnostics = raw.Capabilities(), m.Diagnostics
	info.Calibration = m.Calibration
	info.CameraID, info.CaptureMode, info.Geometry = m.CameraID, m.CaptureMode, m.Geometry
	if m.Layout.Present() {
		info.Layout = m.Layout.Value
	}
	if m.BitDepth.Present() {
		info.Bits = int(m.BitDepth.Value)
	}
	if m.Geometry.ActiveArea.Present() {
		area := m.Geometry.ActiveArea.Value
		info.ActiveLeft, info.ActiveTop, info.ActiveWidth, info.ActiveHeight = area.Min.X, area.Min.Y, area.Dx(), area.Dy()
	}
	if m.Orientation.Present() {
		info.Orientation = int(m.Orientation.Value)
		info.OrientationSource = "libraw-go " + m.Orientation.Source
	}
	switch operation {
	case "identify":
	case "thumb":
		preview, err := raw.Preview(ctx)
		if err != nil {
			return info, nil, rawFailure(err)
		}
		info.Kind, info.Width, info.Height = "jpeg", preview.Width, preview.Height
		info.Orientation, info.OrientationSource = 0, ""
		if preview.Orientation.Present() {
			info.Orientation = int(preview.Orientation.Value)
			info.OrientationSource = "libraw-go " + preview.Orientation.Source
		}
		info.Diagnostics = append(info.Diagnostics, preview.Diagnostics...)
		payload = preview.JPEG
	case "decode":
		plane, err := raw.DecodeRaw(ctx)
		if err != nil {
			return info, nil, rawFailure(err)
		}
		if !info.Capabilities.Render.Available {
			return info, nil, &DecodeError{Code: "raw_render_unsupported", Message: info.Capabilities.Render.Reason}
		}
		pixels, err := libraw.Render(ctx, plane, libraw.RenderOptions{Limits: limits, PreserveOrientation: true})
		if err != nil {
			return info, nil, rawFailure(err)
		}
		info.Kind, info.Width, info.Height = "rgb8", pixels.Bounds().Dx(), pixels.Bounds().Dy()
		if !validDimensions(info.Width, info.Height) {
			return info, nil, &DecodeError{Code: "raw_limit", Message: "render dimensions exceed Piclib limits"}
		}
		payload = make([]byte, info.Width*info.Height*3)
		for y := 0; y < info.Height; y++ {
			if err := ctx.Err(); err != nil {
				return info, nil, err
			}
			for x := 0; x < info.Width; x++ {
				p := pixels.NRGBA64At(x, y)
				i := (y*info.Width + x) * 3
				payload[i], payload[i+1], payload[i+2] = byte(p.R>>8), byte(p.G>>8), byte(p.B>>8)
			}
		}
	default:
		return info, nil, fmt.Errorf("unknown ORF operation %q", operation)
	}
	if err := ctx.Err(); err != nil {
		return info, nil, err
	}
	if err := sourceUnchanged(file, before); err != nil {
		return info, nil, err
	}
	info.Length = len(payload)
	return info, payload, nil
}

// RunRAWWorker runs only against an inherited, read-only source descriptor.
func RunRAWWorker(ctx context.Context, file *os.File, operation string, output io.Writer) error {
	if operation != "identify" && operation != "thumb" && operation != "decode" {
		return fmt.Errorf("invalid ORF worker operation")
	}
	if _, err := sourceStat(file); err != nil {
		return err
	}
	info, payload, err := rawOperation(ctx, file, operation)
	if err != nil {
		var failure *DecodeError
		if !errors.As(err, &failure) {
			return err
		}
		info.ErrorMessage, info.Code = failure.Message, failure.Code
		info.Length = 0
		payload = nil
	}
	header, err := json.Marshal(info)
	if err != nil {
		return err
	}
	if len(header) > 16<<10 {
		return fmt.Errorf("ORF worker header exceeds 16 KiB")
	}
	if _, err := output.Write(append(header, '\n')); err != nil {
		return err
	}
	_, err = output.Write(payload)
	return err
}
