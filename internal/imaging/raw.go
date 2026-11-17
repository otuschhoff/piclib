package imaging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"

	libraw "github.com/otuschhoff/libraw-go"
)

const (
	RawModule  = "github.com/otuschhoff/libraw-go"
	RawVersion = "v0.2.0"
)

type rawResult struct {
	Info    RawInfo
	Pixels  image.Image
	owner   io.Closer
	release func()
}

func (r *rawResult) Close() error {
	if r == nil {
		return nil
	}
	r.Pixels = nil
	var err error
	if r.owner != nil {
		err = r.owner.Close()
		r.owner = nil
	}
	if r.release != nil {
		r.release()
		r.release = nil
	}
	return err
}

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

func (t *Tools) rawOperation(ctx context.Context, file *os.File, operation string) (result *rawResult, resultErr error) {
	info := RawInfo{Decoder: RawModule, DecoderVersion: RawVersion}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var releaseNative func()
	if operation != "identify" {
		if backgroundRendering(ctx) {
			select {
			case t.rawSlot <- struct{}{}:
			default:
				return nil, ErrBackgroundBusy
			}
		} else {
			select {
			case t.rawSlot <- struct{}{}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		releaseNative = func() { <-t.rawSlot; t.resourceReleased(ctx) }
		defer func() {
			if releaseNative != nil {
				releaseNative()
			}
		}()
	}
	before, err := sourceStat(file)
	if err != nil {
		return nil, err
	}
	limits := libraw.Limits{InputBytes: 512 << 20, Pixels: MaxPixels, Dimension: 32768, MetadataBytes: 16 << 20, PreviewBytes: 64 << 20, WorkingBytes: 256 << 20}
	raw, err := libraw.Open(ctx, io.NewSectionReader(file, 0, before.Size()), before.Size(), libraw.OpenOptions{Limits: limits, Budget: t.Budget})
	if err != nil {
		return nil, rawFailure(err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, raw.Close())
		if resultErr != nil && result != nil {
			resultErr = errors.Join(resultErr, result.Close())
			result = nil
		}
	}()
	m := raw.Metadata().Clone()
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
		info.SensorOrientation = info.Orientation
		info.OrientationSource = "libraw-go " + m.Orientation.Source
	}
	result = &rawResult{}
	switch operation {
	case "identify":
	case "thumb":
		preview, err := raw.Preview(ctx)
		if err != nil {
			return nil, rawFailure(err)
		}
		defer func() { resultErr = errors.Join(resultErr, preview.Close()) }()
		info.Kind, info.Width, info.Height = "jpeg", preview.Width, preview.Height
		info.Orientation, info.OrientationSource = 0, ""
		if preview.Orientation.Present() {
			info.Orientation = int(preview.Orientation.Value)
			info.OrientationSource = "libraw-go " + preview.Orientation.Source
		}
		info.Diagnostics = append(info.Diagnostics, preview.Diagnostics...)
		config, err := jpeg.DecodeConfig(contextInput{ctx, io.NewSectionReader(bytes.NewReader(preview.JPEG), 0, int64(len(preview.JPEG)))})
		if err != nil {
			return nil, fmt.Errorf("embedded JPEG header: %w", err)
		}
		if !validDimensions(config.Width, config.Height) || config.Width != preview.Width || config.Height != preview.Height {
			return nil, &DecodeError{Code: "raw_limit", Message: "invalid or over-budget embedded JPEG dimensions"}
		}
		result.release, err = t.acquirePixels(ctx, config.Width, config.Height)
		if err != nil {
			return nil, err
		}
		result.Pixels, err = jpeg.Decode(contextInput{ctx, io.NewSectionReader(bytes.NewReader(preview.JPEG), 0, int64(len(preview.JPEG)))})
		if err != nil {
			return result, fmt.Errorf("embedded JPEG: %w", err)
		}
	case "decode":
		if !info.Capabilities.Raw.Available {
			return nil, &DecodeError{Code: "raw_unsupported", Message: info.Capabilities.Raw.Reason}
		}
		if !info.Capabilities.Render.Available {
			return nil, &DecodeError{Code: "raw_render_unsupported", Message: info.Capabilities.Render.Reason}
		}
		result.release, err = t.acquirePixels(ctx, info.RawWidth, info.RawHeight)
		if err != nil {
			return nil, err
		}
		plane, err := raw.DecodeRaw(ctx)
		if err != nil {
			return result, rawFailure(fmt.Errorf("decode ORF sensor: %w", err))
		}
		defer func() { resultErr = errors.Join(resultErr, plane.Close()) }()
		pixels, err := libraw.Render(ctx, plane, libraw.RenderOptions{Limits: limits, Budget: t.Budget, PreserveOrientation: true})
		if err != nil {
			return result, rawFailure(fmt.Errorf("render ORF sensor: %w", err))
		}
		result.Pixels, result.owner = pixels.NRGBA64, pixels
		info.Kind, info.Width, info.Height = "nrgba64", pixels.Bounds().Dx(), pixels.Bounds().Dy()
		if !validDimensions(info.Width, info.Height) {
			return result, &DecodeError{Code: "raw_limit", Message: "render dimensions exceed Piclib limits"}
		}
	default:
		return nil, fmt.Errorf("unknown ORF operation %q", operation)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := sourceUnchanged(file, before); err != nil {
		return result, err
	}
	result.Info = info
	if operation == "decode" {
		releasePixels, done := result.release, releaseNative
		result.release = func() { releasePixels(); done() }
		releaseNative = nil
	}
	return result, nil
}
