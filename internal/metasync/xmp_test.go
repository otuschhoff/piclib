package metasync

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func packet(body string) []byte {
	return []byte(`<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><r:RDF xmlns:r="` + nsRDF + `"><r:Description r:about="" xmlns:dc="` + nsDC + `" xmlns:xmp="` + nsXMP + `" xmlns:exif="` + nsEXIF + `" xmlns:u="urn:unknown" xmlns:q="urn:qname">` + body + `</r:Description></r:RDF></x:xmpmeta><?xpacket end="w"?>`)
}

func TestXMPPreservesUnknownLexicalSemantics(t *testing.T) {
	unknown := `<!--outer-comment--><u:complex u:type="q:Camera" u:opaque='a &amp; b'><u:child xmlns:q="urn:local" u:name="q:Value">q:Value</u:child><![CDATA[<not-an-element>]]><?owned untouched?></u:complex>`
	input := packet(unknown + `<dc:description u:qualifier="q:Note"><r:Alt><!--alt-comment--><r:li xml:lang="fr">français</r:li><r:li xml:lang="x-default" u:qualifier="q:Caption">old<!--caption-comment--><?caption keep?></r:li></r:Alt></dc:description><dc:subject u:qualifier="q:Tags"><r:Bag><!--bag-comment--><r:li>old</r:li></r:Bag></dc:subject><xmp:Rating u:qualifier="q:Star">1<!--rating-comment--></xmp:Rating>`)
	saved := bytes.Clone(input)
	m := Metadata{Description: ptr(`new & <caption>`), Rating: ptr(5), Tags: ptr([]string{"one", "two & three"}), Date: ptr("2026-11-13T00:00:00Z"), Location: &Location{Latitude: 51.25, Longitude: -0.125}}
	output, err := MergeXMP(input, m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(input, saved) {
		t.Fatal("input modified")
	}
	for _, s := range []string{unknown, `u:qualifier="q:Caption"`, `u:qualifier="q:Tags"`, `u:qualifier="q:Star"`, `<!--caption-comment-->`, `<?caption keep?>`, `<!--alt-comment-->`, `<!--bag-comment-->`, `<!--rating-comment-->`, `<r:li xml:lang="fr">français</r:li>`} {
		if !bytes.Contains(output, []byte(s)) {
			t.Errorf("lost %s\n%s", s, output)
		}
	}
	got, err := ParseXMP(output)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, m) {
		t.Fatalf("got %#v, want %#v", got, m)
	}
	second, err := MergeXMP(output, Metadata{})
	if err != nil || !bytes.Equal(second, output) {
		t.Fatalf("no-op roundtrip: %v", err)
	}
	if bytes.Count(output, []byte("<xmp:Rating")) != 1 {
		t.Fatal("duplicated known property")
	}
}

func TestXMPAttributeAndSelfClosingUpdates(t *testing.T) {
	input := []byte(`<r:RDF xmlns:r="` + nsRDF + `"><r:Description xmlns:p="` + nsXMP + `" xmlns:dc="` + nsDC + `" p:Rating = '2' dc:description="old" r:about=""/></r:RDF>`)
	m := Metadata{Rating: ptr(0), Description: ptr(""), Tags: ptr([]string{}), Date: ptr(""), Location: &Location{}}
	output, err := MergeXMP(input, m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(output, []byte(`p:Rating = '0'`)) || !bytes.Contains(output, []byte(`dc:description=""`)) {
		t.Fatalf("attribute not edited in place: %s", output)
	}
	got, err := ParseXMP(output)
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatalf("%#v: %v", got, err)
	}
	output, err = MergeXMP(output, Metadata{Clear: []Field{FieldRating, FieldDescription, FieldTags, FieldDate, FieldLocation}})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ParseXMP(output)
	if err != nil || !reflect.DeepEqual(got, Metadata{}) {
		t.Fatalf("clear: %#v %v", got, err)
	}
}

func TestXMPEmptyAndLocalizedDescription(t *testing.T) {
	for _, body := range []string{`<dc:description/>`, `<dc:description><r:Alt/></dc:description>`, `<dc:description><r:Alt><r:li xml:lang="de">hallo</r:li></r:Alt></dc:description>`} {
		out, err := MergeXMP(packet(body), Metadata{Description: ptr("hello")})
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseXMP(out)
		if err != nil || got.Description == nil || *got.Description != "hello" {
			t.Fatalf("%s: %v", out, err)
		}
		if strings.Contains(body, "hallo") && !bytes.Contains(out, []byte("hallo")) {
			t.Fatal("lost localized alternative")
		}
	}
	out, err := MergeXMP(nil, Metadata{Rating: ptr(-1)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseXMP(out)
	if err != nil || got.Rating == nil || *got.Rating != -1 {
		t.Fatal(got, err)
	}
}

func TestXMPSecurityAndBudgets(t *testing.T) {
	cases := map[string][]byte{
		"dtd":                     append([]byte(`<!DOCTYPE a [<!ENTITY x "boom">]>`), packet("")...),
		"external":                append([]byte(`<!DOCTYPE a SYSTEM "file:///sensitive">`), packet("")...),
		"directive":               packet(`<!anything>`),
		"entity":                  packet(`<u:thing>&custom;</u:thing>`),
		"depth":                   packet(strings.Repeat("<u:a>", MaxXMLDepth) + strings.Repeat("</u:a>", MaxXMLDepth)),
		"tokens":                  packet(strings.Repeat("<u:a/>", MaxXMLTokens)),
		"bytes":                   bytes.Repeat([]byte(" "), MaxXMPBytes+1),
		"unbound":                 packet(`<missing:thing/>`),
		"duplicate-attr":          packet(`<u:a u:z="1" u:z="2"/>`),
		"duplicate-expanded-attr": packet(`<u:a xmlns:v="urn:unknown" u:z="1" v:z="2"/>`),
		"namespace-rebind-xml":    packet(`<u:a xmlns:xml="urn:wrong"/>`),
		"namespace-prefix-empty":  packet(`<u:a xmlns:v=""/>`),
		"wrong-close":             packet(`<u:a></u:b>`),
		"wrong-qname-close":       packet(`<u:a xmlns:v="urn:unknown"></v:a>`),
		"unclosed":                packet(`<u:a>`),
		"two-roots":               append(packet(""), []byte("<other/>")...),
		"xml-declaration-inside":  packet(`<?xml version="1.0"?>`),
		"rating-structured":       packet(`<xmp:Rating><u:value>3</u:value></xmp:Rating>`),
		"rating-resource":         packet(`<xmp:Rating r:resource="3"/>`),
		"rating-range":            packet(`<xmp:Rating>99</xmp:Rating>`),
		"rating-duplicate":        packet(`<xmp:Rating>1</xmp:Rating><xmp:Rating>2</xmp:Rating>`),
		"rating-attr-and-element": []byte(`<r:RDF xmlns:r="` + nsRDF + `"><r:Description xmlns:p="` + nsXMP + `" p:Rating="2"><p:Rating>3</p:Rating></r:Description></r:RDF>`),
		"extended-element":        packet(`<note:HasExtendedXMP xmlns:note="` + nsNote + `">guid</note:HasExtendedXMP>`),
		"extended-attr":           []byte(`<r:RDF xmlns:r="` + nsRDF + `"><r:Description xmlns:note="` + nsNote + `" note:HasExtendedXMP="guid"/></r:RDF>`),
		"foreign-subject":         []byte(`<r:RDF xmlns:r="` + nsRDF + `"><r:Description r:about="urn:other"/></r:RDF>`),
		"no-description":          []byte(`<r:RDF xmlns:r="` + nsRDF + `"/>`),
		"partial-gps":             packet(`<exif:GPSLatitude>1N</exif:GPSLatitude>`),
		"invalid-gps":             packet(`<exif:GPSLatitude>NaNN</exif:GPSLatitude><exif:GPSLongitude>0E</exif:GPSLongitude>`),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseXMP(input); err == nil {
				t.Fatal("accepted invalid XMP")
			}
			if _, err := MergeXMP(input, Metadata{Rating: ptr(3)}); err == nil {
				t.Fatal("rewrote invalid XMP")
			}
		})
	}
	for _, m := range []Metadata{
		{Rating: ptr(6)}, {Clear: []Field{"unknown"}}, {Rating: ptr(1), Clear: []Field{FieldRating}}, {Clear: []Field{FieldDate, FieldDate}},
		{Description: ptr("bad\x00xml")}, {Description: ptr(string([]byte{0xff}))}, {Location: &Location{Latitude: 91}},
	} {
		if _, err := MergeXMP(nil, m); err == nil {
			t.Errorf("accepted invalid patch %#v", m)
		}
	}
}

func TestXMPRejectsLossyListReplacement(t *testing.T) {
	for _, body := range []string{
		`<dc:subject><r:Bag u:qualifier="q:Type"><r:li>old</r:li></r:Bag></dc:subject>`,
		`<dc:subject><r:Bag><r:li u:qualifier="q:Type">old</r:li></r:Bag></dc:subject>`,
		`<dc:subject><r:Bag><r:li>old<!--annotation--></r:li></r:Bag></dc:subject>`,
	} {
		if _, err := ParseXMP(packet(body)); err != nil {
			t.Fatal("read supported list", err)
		}
		if _, err := MergeXMP(packet(body), Metadata{Tags: ptr([]string{"new"})}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("want unsupported, got %v", err)
		}
	}
}

func TestGPSDegreesMinutesSeconds(t *testing.T) {
	m, err := ParseXMP(packet(`<exif:GPSLatitude>51,15,0N</exif:GPSLatitude><exif:GPSLongitude>0,7.5W</exif:GPSLongitude>`))
	if err != nil || m.Location == nil || *m.Location != (Location{Latitude: 51.25, Longitude: -0.125}) {
		t.Fatalf("%#v: %v", m.Location, err)
	}
}

func TestXMPProvenance(t *testing.T) {
	first := &Provenance{LibraryID: "library-1", PhotoID: "photo-2", VersionID: "version-3", RepresentationID: "representation-4"}
	out, err := MergeXMP(packet(`<u:opaque>private QName q:Value</u:opaque>`), Metadata{Provenance: first})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseXMP(out)
	if err != nil || !reflect.DeepEqual(got.Provenance, first) {
		t.Fatalf("%#v: %v", got, err)
	}
	second := &Provenance{LibraryID: "library-1", RepresentationID: "new-5"}
	out, err = MergeXMP(out, Metadata{Provenance: second})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ParseXMP(out)
	if err != nil || !reflect.DeepEqual(got.Provenance, second) {
		t.Fatalf("%#v: %v", got, err)
	}
	if !bytes.Contains(out, []byte(`<u:opaque>private QName q:Value</u:opaque>`)) {
		t.Fatal("unknown metadata lost")
	}
	out, err = MergeXMP(out, Metadata{Clear: []Field{FieldProvenance}})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ParseXMP(out)
	if err != nil || got.Provenance != nil {
		t.Fatalf("%#v: %v", got, err)
	}
	for _, bad := range []string{"<xml>", "has space", "/path/to/file", strings.Repeat("x", 129)} {
		if _, err := MergeXMP(nil, Metadata{Provenance: &Provenance{LibraryID: bad}}); err == nil {
			t.Fatal("accepted invalid provenance ID")
		}
	}
}

func TestXMPBOMAndDefaultNamespaces(t *testing.T) {
	input := append([]byte{0xef, 0xbb, 0xbf}, []byte(`<?xml version="1.0" encoding="UTF-8"?><RDF xmlns="`+nsRDF+`"><Description xmlns:p="`+nsXMP+`" p:Rating="1"><unknown xmlns="urn:unknown" xmlns:u="urn:local" type="u:QName">u:Value</unknown></Description></RDF>`)...)
	output, err := MergeXMP(input, Metadata{Rating: ptr(4), Description: ptr("caption")})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(output, []byte{0xef, 0xbb, 0xbf}) || !bytes.Contains(output, []byte(`<unknown xmlns="urn:unknown" xmlns:u="urn:local" type="u:QName">u:Value</unknown>`)) {
		t.Fatal("BOM or namespace-scoped unknown changed")
	}
	m, err := ParseXMP(output)
	if err != nil || m.Rating == nil || *m.Rating != 4 {
		t.Fatal(m, err)
	}
}

func FuzzXMP(f *testing.F) {
	f.Add(packet(`<xmp:Rating>1</xmp:Rating>`))
	f.Add([]byte("<notxml"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > MaxXMPBytes {
			return
		}
		_, _ = ParseXMP(b)
		_, _ = MergeXMP(b, Metadata{Rating: ptr(3)})
	})
}
