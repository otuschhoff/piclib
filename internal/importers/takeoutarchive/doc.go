// Package takeoutarchive extracts independently readable ZIP parts into a private
// staging directory. It does not interpret Takeout collections or authorize an
// import. Multipart means numbered ZIP files, not a ZIP spanning multiple disks.
//
// The caller must supply exactly the declared parts, stable ReaderAt sources, and
// an empty, app-owned os.Root with no group/other permissions. The caller must
// exclusively control the root and its ancestors throughout extraction (no
// concurrent filesystem mutations). Files are created exclusively with 0600
// permissions; directories use 0700. Source readers are never written.
//
// All archive metadata is preflighted before destination writes. Content errors,
// cancellation, or I/O errors can still leave partial staging files. On any error
// the report is zero/incomplete: discard the entire owned stage, never publish it.
// The package intentionally does not perform recursive cleanup or rollback.
//
// Only single-disk, non-ZIP64 ZIP files using Store or Deflate are supported.
// Encryption, ZIP64, other formats and link-bearing legacy Unix extra fields
// return ErrUnsupported. Self-extracting prefixes and nonempty directory payloads
// are not accepted. Limits{} selects DefaultLimits; otherwise every limit
// must be positive. Limits cover all parts together, including directory entries.
// Input size includes ZIP headers and comments, not just compressed payloads.
// MaxMetadataBytes bounds central directory allocation before archive/zip reads
// it. Directory entries must describe exactly empty content with a zero CRC.
// MaxDirectories also counts implicit parent directories, preventing directory
// expansion independently of the byte and archive-entry limits.
//
// Successful reports contain deterministic sorted inventories and SHA-256
// evidence for every part and extracted file. Parts are rehashed before success.
// Callers should bind these hashes to their authorized source fences; hashes do
// not themselves authenticate ownership or protect hostile, changing ReaderAt
// implementations. Readers and filesystem operations must return promptly:
// context cancellation is checked between bounded reads, not inside caller I/O.
package takeoutarchive
