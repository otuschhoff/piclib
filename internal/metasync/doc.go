// Package metasync implements lossless-container XMP metadata synchronization.
//
// Metadata patches own dc:description (the x-default rdf:Alt item or a simple
// scalar), dc:subject/rdf:Bag, xmp:Rating (-1 through 5), xmp:CreateDate, and
// exif:GPSLatitude/GPSLongitude (decimal degrees exposed through Location).
// Dates are opaque XMP strings; caller policy validates date/time semantics.
// Provenance optionally owns four IDs under NamespacePiclib. No face-analysis
// data is emitted. Other EXIF GPS fields and all legacy binary EXIF remain opaque.
//
// Nil patch fields are untouched, non-nil fields set even empty values, and
// Clear removes properties. A Provenance value replaces that entire ID group:
// its empty strings remove individual IDs. Parsed Metadata has nil for missing
// properties and never contains Clear entries.
//
// XMP uses bounded UTF-8 XML lexical edits, not reserialization: unknown XML
// bytes, namespaces, QName-valued content, comments and processing instructions
// retain their original scope/spelling. Qualified tag-list replacements and
// other representations that could discard unknown information fail closed.
// DTDs/directives, custom entities, duplicate owned properties, non-local RDF
// subjects and extended XMP are rejected. XMP is capped at 4 MiB, depth 64 and
// 100,000 XML tokens; JPEG standard packets additionally fit one APP1 segment.
//
// JPEG operations stream at most 8 GiB with memory independent of image size.
// They validate container framing, not the compressed image codec. They never
// decode pixels, rotate, recompress, open files, execute programs or handle ORF.
// They preserve every non-XMP byte, including opaque EXIF/MakerNotes, ICC,
// unknown markers, entropy-coded scans, restart markers and trailing bytes.
// Legacy EXIF values can differ from updated XMP; JPEGReport flags this.
//
// A streaming rewrite may return an error after partial output, including for
// conflicting packets discovered late. The caller must stage and discard such
// output, enforce source/destination separation, revisions, consent/policy and
// journal durability, then reopen and verify before publication.
package metasync
