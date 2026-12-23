package drivesync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
)

// Self-contained reversible obfuscation envelope for private photos stored in
// Google Drive. Prevents Drive from generating thumbnails, indexing EXIF, or
// exposing original filenames while ensuring every private blob remains 100%
// recoverable from Drive alone without a separate key file.
//
// Wire layout:
//
//	[0:12]  magic: "PICLIBOBF1\x00\x00"
//	[12:28] nonce: 16 random bytes (AES-256-CTR IV)
//	[28:]   AES-256-CTR(key=SHA256("piclib-private-obfuscation-v1:" || nonce), iv=nonce, plaintext)
const (
	obfuscatedMagic       = "PICLIBOBF1\x00\x00"
	obfuscatedNonceBytes  = 16
	obfuscatedHeaderBytes = 28
	obfuscatedKeyDomain   = "piclib-private-obfuscation-v1:"
)

func obfuscatedPayloadName(key string) string {
	return "priv-" + hash([]byte("piclib-private-name-v1:" + key))[:16] + ".bin"
}

func isObfuscatedName(name string) bool {
	return strings.HasPrefix(name, "priv-") && strings.HasSuffix(name, ".bin") && len(name) == len("priv-")+16+len(".bin")
}

func obfuscationStream(nonce []byte) (cipher.Stream, error) {
	if len(nonce) != obfuscatedNonceBytes {
		return nil, fmt.Errorf("invalid obfuscation nonce length")
	}
	h := sha256.New()
	h.Write([]byte(obfuscatedKeyDomain))
	h.Write(nonce)
	block, err := aes.NewCipher(h.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewCTR(block, nonce), nil
}

func obfuscateBytes(plain []byte) ([]byte, error) {
	out := make([]byte, obfuscatedHeaderBytes+len(plain))
	copy(out[:len(obfuscatedMagic)], obfuscatedMagic)
	nonce := out[len(obfuscatedMagic):obfuscatedHeaderBytes]
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	stream, err := obfuscationStream(nonce)
	if err != nil {
		return nil, err
	}
	stream.XORKeyStream(out[obfuscatedHeaderBytes:], plain)
	return out, nil
}

func deobfuscateBytes(raw []byte) ([]byte, bool, error) {
	if len(raw) < obfuscatedHeaderBytes || string(raw[:len(obfuscatedMagic)]) != obfuscatedMagic {
		return raw, false, nil
	}
	nonce := raw[len(obfuscatedMagic):obfuscatedHeaderBytes]
	stream, err := obfuscationStream(nonce)
	if err != nil {
		return nil, false, err
	}
	plain := make([]byte, len(raw)-obfuscatedHeaderBytes)
	stream.XORKeyStream(plain, raw[obfuscatedHeaderBytes:])
	return plain, true, nil
}
