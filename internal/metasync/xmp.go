package metasync

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	nsRDF  = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsDC   = "http://purl.org/dc/elements/1.1/"
	nsXMP  = "http://ns.adobe.com/xap/1.0/"
	nsEXIF = "http://ns.adobe.com/exif/1.0/"
	nsNote = "http://ns.adobe.com/xmp/note/"
	nsXML  = "http://www.w3.org/XML/1998/namespace"
)

type attribute struct {
	name               xml.Name
	value              string
	start, end         int // quoted value contents, not the quote delimiters
	fullStart, fullEnd int
}

type element struct {
	name                            xml.Name
	start, openEnd, closeStart, end int
	selfClosing                     bool
	attrs                           []attribute
	children                        []*element
	text                            strings.Builder
}

type document struct {
	data        []byte
	root        *element
	description *element
	props       map[xml.Name]property
}

type property struct {
	element *element
	attr    *attribute
}

func unsupported(reason string) error { return fmt.Errorf("%w: %s", ErrUnsupported, reason) }

// ParseXMP reads the owned properties from a standard RDF XMP packet. Unknown
// properties remain opaque. Ambiguous subjects, duplicate owned properties,
// extended XMP and unsupported owned-property shapes fail closed.
func ParseXMP(data []byte) (Metadata, error) {
	d, err := parseDocument(data)
	if err != nil {
		return Metadata{}, err
	}
	return d.metadata()
}

func parseDocument(data []byte) (*document, error) {
	if len(data) > MaxXMPBytes {
		return nil, ErrLimit
	}
	if len(data) == 0 || !utf8.Valid(data) {
		return nil, errors.New("XMP must be nonempty UTF-8 XML")
	}
	offset := 0
	if bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		offset = 3
	}
	dec := xml.NewDecoder(bytes.NewReader(data[offset:]))
	d := &document{data: data, props: map[xml.Name]property{}}
	var stack []*element
	var spaces []map[string]string
	count := 0
	for {
		start := offset + int(dec.InputOffset())
		t, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid XMP XML: %w", err)
		}
		end := offset + int(dec.InputOffset())
		count++
		if count > MaxXMLTokens {
			return nil, ErrLimit
		}
		switch t := t.(type) {
		case xml.Directive:
			return nil, unsupported("XML directives/DTD are forbidden")
		case xml.StartElement:
			if len(stack) >= MaxXMLDepth {
				return nil, ErrLimit
			}
			ns := map[string]string{"xml": nsXML}
			if len(spaces) > 0 {
				for k, v := range spaces[len(spaces)-1] {
					ns[k] = v
				}
			}
			declared := map[string]bool{}
			for _, a := range t.Attr {
				p := ""
				isNS := a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
				if !isNS {
					continue
				}
				if a.Name.Space == "xmlns" {
					p = a.Name.Local
				}
				if declared[p] || p == "xmlns" || a.Value == "http://www.w3.org/2000/xmlns/" ||
					(p == "xml" && a.Value != nsXML) || (p != "xml" && a.Value == nsXML) || (p != "" && a.Value == "") {
					return nil, errors.New("invalid namespace declaration")
				}
				declared[p] = true
				ns[p] = a.Value
			}
			name, err := resolve(t.Name, ns, false)
			if err != nil {
				return nil, err
			}
			n := &element{name: name, start: start, openEnd: end, selfClosing: bytes.HasSuffix(bytes.TrimSpace(data[start:end]), []byte("/>"))}
			n.attrs, err = attributes(data, start, end, t.Attr, ns)
			if err != nil {
				return nil, err
			}
			if name.Space == nsNote && name.Local == "HasExtendedXMP" {
				return nil, unsupported("extended XMP")
			}
			for _, a := range n.attrs {
				if a.name.Space == nsNote && a.name.Local == "HasExtendedXMP" {
					return nil, unsupported("extended XMP")
				}
			}
			if len(stack) == 0 {
				if d.root != nil {
					return nil, errors.New("multiple XML roots")
				}
				d.root = n
			} else {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, n)
			}
			stack = append(stack, n)
			spaces = append(spaces, ns)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("unmatched XML end tag")
			}
			n := stack[len(stack)-1]
			name, err := resolve(t.Name, spaces[len(spaces)-1], false)
			if err != nil || name != n.name {
				return nil, errors.New("mismatched XML end tag")
			}
			// RawToken does not check lexical QName equality.
			rawOpen := rawQName(data[n.start+1 : n.openEnd])
			if !n.selfClosing && rawOpen != rawQName(data[start+2:end]) {
				return nil, errors.New("mismatched XML QName")
			}
			n.closeStart = start
			n.end = end
			if n.selfClosing {
				n.closeStart = n.openEnd
			}
			stack = stack[:len(stack)-1]
			spaces = spaces[:len(spaces)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			} else if strings.TrimSpace(string(t)) != "" {
				return nil, errors.New("text outside XML root")
			}
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml") && (t.Target != "xml" || start != offset) {
				return nil, errors.New("misplaced XML declaration")
			}
		}
	}
	if len(stack) != 0 || d.root == nil {
		return nil, errors.New("incomplete XML document")
	}
	var walk func(*element, *element) error
	walk = func(n, parent *element) error {
		if n.name == (xml.Name{Space: nsRDF, Local: "Description"}) && parent != nil && parent.name == (xml.Name{Space: nsRDF, Local: "RDF"}) {
			about := ""
			for _, a := range n.attrs {
				if a.name == (xml.Name{Space: nsRDF, Local: "nodeID"}) {
					return unsupported("non-local RDF node subject")
				}
				if a.name == (xml.Name{Space: nsRDF, Local: "about"}) {
					about = a.value
				}
			}
			if about != "" {
				return unsupported("non-local RDF subject")
			}
			if d.description == nil {
				d.description = n
			}
			for i := range n.attrs {
				a := &n.attrs[i]
				if owned(a.name) {
					if err := d.add(a.name, property{attr: a}); err != nil {
						return err
					}
				}
			}
			for _, c := range n.children {
				if owned(c.name) {
					if err := d.add(c.name, property{element: c}); err != nil {
						return err
					}
				}
			}
		}
		for _, c := range n.children {
			if err := walk(c, n); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(d.root, nil); err != nil {
		return nil, err
	}
	if d.description == nil {
		return nil, unsupported("missing rdf:RDF/rdf:Description")
	}
	return d, nil
}

func rawQName(b []byte) string {
	for i, c := range b {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '/' || c == '>' {
			return string(b[:i])
		}
	}
	return string(b)
}

func resolve(n xml.Name, ns map[string]string, attr bool) (xml.Name, error) {
	if strings.Contains(n.Local, ":") || strings.Contains(n.Space, ":") {
		return xml.Name{}, errors.New("invalid XML QName")
	}
	if n.Space == "" && attr {
		return n, nil
	}
	uri, ok := ns[n.Space]
	if n.Space != "" && !ok {
		return xml.Name{}, errors.New("undeclared XML prefix")
	}
	return xml.Name{Space: uri, Local: n.Local}, nil
}

// attributes maps decoded attribute names to original lexical value spans.
func attributes(data []byte, start, end int, attrs []xml.Attr, ns map[string]string) ([]attribute, error) {
	pos := start + 1 + len(rawQName(data[start+1:end]))
	var out []attribute
	seen := map[xml.Name]bool{}
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	for _, a := range attrs {
		for pos < end && space(data[pos]) {
			pos++
		}
		fullStart := pos
		for pos < end && !space(data[pos]) && data[pos] != '=' {
			pos++
		}
		for pos < end && space(data[pos]) {
			pos++
		}
		if pos >= end || data[pos] != '=' {
			return nil, errors.New("invalid XML attribute")
		}
		pos++
		for pos < end && space(data[pos]) {
			pos++
		}
		if pos >= end || (data[pos] != '\'' && data[pos] != '"') {
			return nil, errors.New("invalid XML attribute quote")
		}
		quote := data[pos]
		pos++
		valueStart := pos
		for pos < end && data[pos] != quote {
			pos++
		}
		if pos >= end {
			return nil, errors.New("unterminated XML attribute")
		}
		valueEnd := pos
		pos++
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
			continue
		}
		n, err := resolve(a.Name, ns, true)
		if err != nil {
			return nil, err
		}
		if seen[n] {
			return nil, errors.New("duplicate XML attribute")
		}
		seen[n] = true
		out = append(out, attribute{name: n, value: a.Value, start: valueStart, end: valueEnd, fullStart: fullStart, fullEnd: pos})
	}
	return out, nil
}

func owned(n xml.Name) bool {
	return (n.Space == nsDC && (n.Local == "description" || n.Local == "subject")) ||
		(n.Space == nsXMP && (n.Local == "Rating" || n.Local == "CreateDate")) ||
		(n.Space == nsEXIF && (n.Local == "GPSLatitude" || n.Local == "GPSLongitude")) ||
		(n.Space == NamespacePiclib && (n.Local == "LibraryID" || n.Local == "PhotoID" || n.Local == "VersionID" || n.Local == "RepresentationID"))
}

func (d *document) add(n xml.Name, p property) error {
	if _, ok := d.props[n]; ok {
		return unsupported("duplicate owned property " + n.Local)
	}
	d.props[n] = p
	return nil
}

func scalar(p property) (string, error) {
	if p.attr != nil {
		return p.attr.value, nil
	}
	if len(p.element.children) > 0 {
		return "", unsupported("structured scalar property")
	}
	for _, a := range p.element.attrs {
		if a.name.Space == nsRDF {
			return "", unsupported("RDF-qualified scalar property")
		}
	}
	return p.element.text.String(), nil
}

func language(n *element) string {
	for _, a := range n.attrs {
		if a.name == (xml.Name{Space: nsXML, Local: "lang"}) {
			return a.value
		}
	}
	return ""
}

func description(p property) (string, *element, error) {
	if p.attr != nil {
		return p.attr.value, nil, nil
	}
	n := p.element
	for _, a := range n.attrs {
		if a.name.Space == nsRDF {
			return "", nil, unsupported("RDF-qualified description")
		}
	}
	if len(n.children) == 0 {
		s, e := scalar(p)
		return s, n, e
	}
	if len(n.children) != 1 || n.children[0].name != (xml.Name{Space: nsRDF, Local: "Alt"}) || strings.TrimSpace(n.text.String()) != "" {
		return "", nil, unsupported("description is not rdf:Alt")
	}
	var chosen *element
	for _, li := range n.children[0].children {
		if li.name != (xml.Name{Space: nsRDF, Local: "li"}) {
			return "", nil, unsupported("non-li description alternative")
		}
		if language(li) == "x-default" {
			if chosen != nil {
				return "", nil, unsupported("duplicate default description")
			}
			chosen = li
		}
	}
	if chosen == nil {
		return "", nil, nil
	}
	s, e := scalar(property{element: chosen})
	return s, chosen, e
}

func tags(p property) ([]string, error) {
	if p.attr != nil {
		return nil, unsupported("attribute tag list")
	}
	n := p.element
	for _, a := range n.attrs {
		if a.name.Space == nsRDF {
			return nil, unsupported("RDF-qualified tag list")
		}
	}
	if len(n.children) != 1 || n.children[0].name != (xml.Name{Space: nsRDF, Local: "Bag"}) || strings.TrimSpace(n.text.String()) != "" {
		return nil, unsupported("tags are not rdf:Bag")
	}
	out := []string{}
	for _, li := range n.children[0].children {
		if li.name != (xml.Name{Space: nsRDF, Local: "li"}) {
			return nil, unsupported("non-li tag")
		}
		s, e := scalar(property{element: li})
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *document) metadata() (Metadata, error) {
	var m Metadata
	for n, p := range d.props {
		if n.Space == NamespacePiclib {
			s, e := scalar(p)
			if e != nil {
				return m, e
			}
			if s == "" {
				return m, unsupported("empty provenance ID")
			}
			if m.Provenance == nil {
				m.Provenance = &Provenance{}
			}
			switch n.Local {
			case "LibraryID":
				m.Provenance.LibraryID = s
			case "PhotoID":
				m.Provenance.PhotoID = s
			case "VersionID":
				m.Provenance.VersionID = s
			case "RepresentationID":
				m.Provenance.RepresentationID = s
			}
			continue
		}
		switch n.Local {
		case "description":
			s, target, err := description(p)
			if err != nil {
				return m, err
			}
			if p.attr != nil || target != nil {
				m.Description = &s
			}
		case "subject":
			s, err := tags(p)
			if err != nil {
				return m, err
			}
			m.Tags = &s
		case "Rating":
			s, err := scalar(p)
			if err != nil {
				return m, err
			}
			v, err := strconv.Atoi(strings.TrimSpace(s))
			if err != nil || v < -1 || v > 5 {
				return m, errors.New("invalid XMP rating")
			}
			m.Rating = &v
		case "CreateDate":
			s, err := scalar(p)
			if err != nil {
				return m, err
			}
			m.Date = &s
		}
	}
	lat, hasLat := d.props[xml.Name{Space: nsEXIF, Local: "GPSLatitude"}]
	lon, hasLon := d.props[xml.Name{Space: nsEXIF, Local: "GPSLongitude"}]
	if hasLat != hasLon {
		return m, unsupported("incomplete GPS coordinate pair")
	}
	if hasLat {
		a, e := scalar(lat)
		if e != nil {
			return m, e
		}
		b, e := scalar(lon)
		if e != nil {
			return m, e
		}
		x, e := parseCoordinate(a, true)
		if e != nil {
			return m, e
		}
		y, e := parseCoordinate(b, false)
		if e != nil {
			return m, e
		}
		m.Location = &Location{Latitude: x, Longitude: y}
	}
	return m, m.validate()
}

func parseCoordinate(s string, lat bool) (float64, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return 0, errors.New("invalid GPS coordinate")
	}
	dir := s[len(s)-1]
	s = s[:len(s)-1]
	if (lat && dir != 'N' && dir != 'S') || (!lat && dir != 'E' && dir != 'W') {
		return 0, errors.New("invalid GPS direction")
	}
	parts := strings.Split(s, ",")
	if len(parts) < 1 || len(parts) > 3 {
		return 0, errors.New("invalid GPS coordinate")
	}
	v := 0.0
	factor := 1.0
	for i, p := range parts {
		x, e := strconv.ParseFloat(p, 64)
		if e != nil || x < 0 || (i > 0 && x >= 60) {
			return 0, errors.New("invalid GPS coordinate")
		}
		v += x / factor
		factor *= 60
	}
	if dir == 'S' || dir == 'W' {
		v = -v
	}
	l := Location{Longitude: v}
	if lat {
		l = Location{Latitude: v}
	}
	if err := (Metadata{Location: &l}).validate(); err != nil {
		return 0, err
	}
	return v, nil
}

type edit struct {
	start, end int
	value      string
}

func escaped(s string) (string, error) {
	var b bytes.Buffer
	if !utf8.ValidString(s) {
		return "", errors.New("metadata is not UTF-8")
	}
	for _, r := range s {
		if r < 0x20 && r != '\t' && r != '\r' && r != '\n' || r == 0xfffe || r == 0xffff {
			return "", errors.New("invalid XML character")
		}
	}
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return "", err
	}
	return b.String(), nil
}

// MergeXMP applies a patch without reserializing the document. Untouched bytes,
// namespace declarations, comments, processing instructions and QName-valued
// unknown attributes/text are preserved verbatim. It does not interpret or
// rewrite xpacket padding/byte-count declarations.
func MergeXMP(data []byte, m Metadata) ([]byte, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		data = []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><r:RDF xmlns:r="` + nsRDF + `"><r:Description r:about=""></r:Description></r:RDF></x:xmpmeta>`)
	}
	d, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	if _, err = d.metadata(); err != nil {
		return nil, err
	}
	clears := map[Field]bool{}
	for _, f := range m.Clear {
		clears[f] = true
	}
	var edits []edit
	var appendProps strings.Builder
	set := func(n xml.Name, value, markup string, clear bool) error {
		p, ok := d.props[n]
		if clear {
			if ok {
				if p.attr != nil {
					edits = append(edits, edit{p.attr.fullStart, p.attr.fullEnd, ""})
				} else {
					edits = append(edits, edit{p.element.start, p.element.end, ""})
				}
			}
			return nil
		}
		if !ok {
			appendProps.WriteString(markup)
			return nil
		}
		if p.attr != nil {
			if n.Local == "subject" {
				return unsupported("attribute tag list")
			}
			edits = append(edits, edit{p.attr.start, p.attr.end, value})
			return nil
		}
		node := p.element
		if n.Local == "description" {
			_, target, e := description(p)
			if e != nil {
				return e
			}
			if target == nil {
				alt := node.children[0]
				add := `<m:li xmlns:m="` + nsRDF + `" xml:lang="x-default">` + value + `</m:li>`
				return insertInner(d, alt, add, &edits)
			}
			node = target
		} else if n.Local == "subject" {
			bag := node.children[0]
			// Replacing a list must not discard comments or qualified list items.
			if strings.TrimSpace(bag.text.String()) != "" || len(bag.attrs) > 0 {
				return unsupported("qualified tag bag")
			}
			var items strings.Builder
			for _, li := range bag.children {
				if len(li.attrs) > 0 {
					return unsupported("qualified tag item")
				}
				inner := string(data[li.openEnd:li.closeStart])
				if strings.Contains(inner, "<!--") || strings.Contains(inner, "<?") {
					return unsupported("annotated tag item")
				}
			}
			// Keep all non-item bytes (including comments) within the Bag.
			for _, li := range bag.children {
				edits = append(edits, edit{li.start, li.end, ""})
			}
			items.WriteString(value)
			return insertInner(d, bag, items.String(), &edits)
		}
		if _, e := scalar(property{element: node}); e != nil {
			return e
		}
		return replaceText(d, node, value, &edits)
	}
	for _, spec := range []struct {
		field  Field
		name   xml.Name
		prefix string
	}{
		{FieldDescription, xml.Name{Space: nsDC, Local: "description"}, "dc"},
		{FieldRating, xml.Name{Space: nsXMP, Local: "Rating"}, "xmp"},
		{FieldTags, xml.Name{Space: nsDC, Local: "subject"}, "dc"},
		{FieldDate, xml.Name{Space: nsXMP, Local: "CreateDate"}, "xmp"},
		{FieldLocation, xml.Name{Space: nsEXIF, Local: "GPSLatitude"}, "exif"},
		{FieldLocation, xml.Name{Space: nsEXIF, Local: "GPSLongitude"}, "exif"},
		{FieldProvenance, xml.Name{Space: NamespacePiclib, Local: "LibraryID"}, "piclib"},
		{FieldProvenance, xml.Name{Space: NamespacePiclib, Local: "PhotoID"}, "piclib"},
		{FieldProvenance, xml.Name{Space: NamespacePiclib, Local: "VersionID"}, "piclib"},
		{FieldProvenance, xml.Name{Space: NamespacePiclib, Local: "RepresentationID"}, "piclib"},
	} {
		var raw string
		active := clears[spec.field]
		clear := clears[spec.field]
		switch spec.field {
		case FieldDescription:
			if m.Description != nil {
				raw = *m.Description
				active = true
			}
		case FieldRating:
			if m.Rating != nil {
				raw = strconv.Itoa(*m.Rating)
				active = true
			}
		case FieldDate:
			if m.Date != nil {
				raw = *m.Date
				active = true
			}
		case FieldTags:
			if m.Tags != nil {
				active = true
			}
		case FieldLocation:
			if m.Location != nil {
				v := m.Location.Latitude
				dir := "N"
				if spec.name.Local == "GPSLongitude" {
					v = m.Location.Longitude
					dir = "E"
				}
				if v < 0 {
					v = -v
					if dir == "N" {
						dir = "S"
					} else {
						dir = "W"
					}
				}
				degrees := math.Floor(v)
				raw = strconv.FormatFloat(degrees, 'f', 0, 64) + "," + strconv.FormatFloat((v-degrees)*60, 'f', -1, 64) + dir
				active = true
			}
		case FieldProvenance:
			if m.Provenance != nil {
				switch spec.name.Local {
				case "LibraryID":
					raw = m.Provenance.LibraryID
				case "PhotoID":
					raw = m.Provenance.PhotoID
				case "VersionID":
					raw = m.Provenance.VersionID
				case "RepresentationID":
					raw = m.Provenance.RepresentationID
				}
				active = true
				clear = raw == ""
			}
		}
		if !active {
			continue
		}
		value, e := escaped(raw)
		if e != nil {
			return nil, e
		}
		body := value
		if spec.field == FieldDescription {
			body = `<m:Alt xmlns:m="` + nsRDF + `"><m:li xml:lang="x-default">` + value + `</m:li></m:Alt>`
		}
		if spec.field == FieldTags {
			var b strings.Builder
			if m.Tags != nil {
				for _, tag := range *m.Tags {
					s, e := escaped(tag)
					if e != nil {
						return nil, e
					}
					b.WriteString(`<m:li xmlns:m="` + nsRDF + `">` + s + `</m:li>`)
				}
			}
			value = b.String()
			body = `<m:Bag xmlns:m="` + nsRDF + `">` + value + `</m:Bag>`
		}
		q := spec.prefix + ":" + spec.name.Local
		markup := "<" + q + ` xmlns:` + spec.prefix + `="` + spec.name.Space + `">` + body + "</" + q + ">"
		if e := set(spec.name, value, markup, clear); e != nil {
			return nil, e
		}
	}
	if appendProps.Len() > 0 {
		if err := insertInner(d, d.description, appendProps.String(), &edits); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start == edits[j].start {
			return edits[i].end < edits[j].end
		}
		return edits[i].start < edits[j].start
	})
	var out bytes.Buffer
	pos := 0
	for _, e := range edits {
		if e.start < pos {
			return nil, errors.New("overlapping XMP edits")
		}
		if out.Len()+e.start-pos+len(e.value) > MaxXMPBytes {
			return nil, ErrLimit
		}
		out.Write(data[pos:e.start])
		out.WriteString(e.value)
		pos = e.end
	}
	if out.Len()+len(data)-pos > MaxXMPBytes {
		return nil, ErrLimit
	}
	out.Write(data[pos:])
	result := out.Bytes()
	if _, e := ParseXMP(result); e != nil {
		return nil, e
	}
	return result, nil
}

func insertInner(d *document, n *element, value string, edits *[]edit) error {
	if n.selfClosing {
		q := rawQName(d.data[n.start+1 : n.openEnd])
		*edits = append(*edits, edit{n.openEnd - 2, n.openEnd, ">" + value + "</" + q + ">"})
	} else {
		*edits = append(*edits, edit{n.closeStart, n.closeStart, value})
	}
	return nil
}

func replaceText(d *document, n *element, value string, edits *[]edit) error {
	if n.selfClosing {
		return insertInner(d, n, value, edits)
	}
	// Preserve comments and PIs rather than replace all inner bytes.
	dec := xml.NewDecoder(bytes.NewReader(d.data[n.openEnd:n.closeStart]))
	start := n.openEnd
	inserted := false
	for {
		a := start + int(dec.InputOffset())
		t, e := dec.RawToken()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		b := start + int(dec.InputOffset())
		if _, ok := t.(xml.CharData); ok {
			v := ""
			if !inserted {
				v = value
				inserted = true
			}
			*edits = append(*edits, edit{a, b, v})
		}
	}
	if !inserted {
		*edits = append(*edits, edit{n.closeStart, n.closeStart, value})
	}
	return nil
}
