package drivesync

import (
	"path"
	"strings"
)

func uploadMIME(name string) string {
	if isManifest(path.Base(name)) {
		return "application/json"
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".tif", ".tiff":
		return "image/tiff"
	case ".orf":
		return "image/x-olympus-orf"
	case ".xmp":
		return "application/rdf+xml"
	default:
		return "application/octet-stream"
	}
}

func canonicalPayloadFormat(format string) (string, error) {
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		return "jpeg", nil
	case "tiff", "tif":
		return "tiff", nil
	case "png":
		return "png", nil
	case "orf":
		return "orf", nil
	default:
		return "", ErrUnsupported
	}
}

func payloadMIME(mime string) bool {
	switch strings.ToLower(mime) {
	case "", "application/octet-stream", "image/jpeg", "image/jpg", "image/png", "image/tiff", "image/x-tiff", "image/x-olympus-orf", "image/olympus-orf", "application/rdf+xml", "application/xml", "text/xml":
		return true
	default:
		return false
	}
}
