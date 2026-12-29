package organize

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const MaxFiles = 20000

type Sidecar struct {
	Path      string
	Signature source.Signature
}
type File struct {
	Photo, Version, Representation, ID, Root catalog.ID
	VersionNumber                            int
	Description, Path, Format, SHA256        string
	Revision                                 int64
	Signature                                source.Signature
	Date                                     catalog.DateValue
	DateIssue                                string
	Sidecar                                  *Sidecar
}
type Options struct {
	Prefix                          string
	BaseBytes, NameBytes, PathBytes int
	LabelOriginal                   bool
}
type Item struct {
	File                            File
	Destination, SidecarDestination string
	Warnings                        []string
	Errors                          []string
}
type Plan struct {
	Items         []Item
	RequiredBytes int64
}

func CollisionKey(value string) string { return cases.Fold().String(norm.NFC.String(value)) }

func reservedName(value string) bool {
	upper := strings.ToUpper(strings.Split(value, ".")[0])
	return upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL" || upper == "CLOCK$" || len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && upper[3] >= '1' && upper[3] <= '9'
}

var (
	redundantExtPattern = regexp.MustCompile(`(?i)\.(?:jpe?g|png|heic|heif|webp|tiff?|orf|cr2|cr3|nef|arw|dng|rw2|gif|bmp)$`)
	managedTailRe       = regexp.MustCompile(`(?i)(?:\s*-\s*v\d+)?\s*\([a-z0-9]{1,8}\)\s*$`)
	embeddedDateTimeRe  = []*regexp.Regexp{
		regexp.MustCompile(`(?:19|20)\d{2}[-_.]?(?:0[1-9]|1[0-2])[-_.]?(?:0[1-9]|[12]\d|3[01])[T_ .\-]+(?:[01]\d|2[0-3])[-_.:]?[0-5]\d(?:[-_.:]?[0-5]\d)?(?:\.\d+)?`),
		regexp.MustCompile(`(?:19|20)\d{2}[-_.](?:0[1-9]|1[0-2])[-_.](?:0[1-9]|[12]\d|3[01])`),
		regexp.MustCompile(`(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])`),
	}
	bareCameraNameRe = regexp.MustCompile(`(?i)^(?:img|pxl|dsc|dscn|dscf|vid|mov|photo|pic|image|screenshot|bildschirmfoto|whatsapp\s*image|signal|mvimg|burst|pano|hdr|raw)(?:[\s\-_.]*(?:wa\d+|hdr|mp|burst\d*|cover|\d+))*(?:\s*\(\d+\))?$`)
	copyNumberOnlyRe = regexp.MustCompile(`^\(\d+\)$`)
	sepCollapseRe    = regexp.MustCompile(`[\s\-_.,]+`)
)

// CleanManagedName strips redundant embedded date/time tokens (when a capture
// date is already known), prior managed version/ID suffixes, "undated - "
// prefixes, and redundant media extensions, returning "(no name)" when only a
// date/time, copy number, or bare camera prefix remains.
func CleanManagedName(raw string, hasResolvedDate bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return s
	}
	noExt := strings.TrimSpace(redundantExtPattern.ReplaceAllString(s, ""))
	// Strip prior Piclib managed suffixes like " - v1 (86t)" and any nested ".jpg"
	// left behind by an earlier migration filename.
	for range 2 {
		trimmed := strings.TrimSpace(managedTailRe.ReplaceAllString(noExt, ""))
		trimmed = strings.TrimSpace(redundantExtPattern.ReplaceAllString(trimmed, ""))
		if trimmed == noExt {
			break
		}
		noExt = trimmed
	}
	if !hasResolvedDate {
		trimmed := strings.TrimSpace(strings.TrimPrefix(noExt, "undated - "))
		if trimmed != "" {
			return trimmed
		}
		return noExt
	}
	if strings.EqualFold(noExt, "(no name)") || strings.EqualFold(noExt, "no name") || strings.EqualFold(noExt, "(noname)") {
		return "(no name)"
	}
	candidate := noExt
	stripped := false
	for _, re := range embeddedDateTimeRe {
		next := re.ReplaceAllString(candidate, " ")
		if next != candidate {
			stripped = true
			candidate = next
		}
	}
	if !stripped {
		if strings.EqualFold(noExt, "(no name)") || strings.EqualFold(noExt, "no name") || strings.EqualFold(noExt, "(noname)") || bareCameraNameRe.MatchString(noExt) || copyNumberOnlyRe.MatchString(noExt) {
			return "(no name)"
		}
		return noExt
	}
	candidate = strings.Trim(candidate, " \t-_.,")
	candidate = strings.Join(strings.Fields(candidate), " ")
	if candidate == "" || strings.EqualFold(candidate, "(no name)") || strings.EqualFold(candidate, "no name") || strings.EqualFold(candidate, "(noname)") || bareCameraNameRe.MatchString(candidate) || copyNumberOnlyRe.MatchString(candidate) || strings.Trim(sepCollapseRe.ReplaceAllString(candidate, ""), " ") == "" {
		return "(no name)"
	}
	return candidate
}

func description(value, original string, hasResolvedDate bool) (string, []string) {
	warnings := []string{}
	if value == "" {
		value = strings.TrimSuffix(path.Base(original), path.Ext(original))
		warnings = append(warnings, "Description uses the original filename stem")
	}
	value = CleanManagedName(value, hasResolvedDate)
	before := value
	value = norm.NFC.String(value)
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, value)
	value = strings.TrimRight(strings.Join(strings.Fields(value), " "), ". ")
	runes := []rune(value)
	if len(runes) > 60 {
		value = strings.TrimRight(string(runes[:60]), ". ")
		warnings = append(warnings, "Filename description shortened to 60 characters; catalog text is unchanged")
	}
	if value == "" || reservedName(value) {
		value = "photo"
		warnings = append(warnings, "Empty or reserved description replaced with photo")
	}
	if value != before {
		warnings = append(warnings, "Filename text normalized for filesystem safety; catalog text is unchanged")
	}
	return value, warnings
}

func dateParts(date catalog.DateValue) (prefix, folder string, warnings []string, err error) {
	warnings = []string{}
	if date.Precision == "" {
		date.Precision = "unknown"
	}
	policy := date.EffectiveZone
	if policy == "" {
		policy = "UTC"
	}
	validated, validateErr := catalog.ResolveDate(date.DateInput, policy)
	if validateErr != nil {
		return "", "", nil, validateErr
	}
	if date.Precision == "unknown" || date.Precision == "year" || date.Precision == "month" || date.Precision == "day" {
		if date.UTC != nil {
			return "", "", nil, fmt.Errorf("partial/unknown date cannot contain an invented UTC instant")
		}
	} else if date.UTC != nil && (validated.UTC == nil || *validated.UTC != *date.UTC) {
		return "", "", nil, fmt.Errorf("resolved UTC does not match preserved source date and timezone")
	}
	switch date.Precision {
	case "", "unknown":
		warnings = append(warnings, "Capture date is unknown; no filesystem time or calendar components are invented")
		return "undated", "UnknownDate", warnings, nil
	case "year", "month", "day":
		if _, err := catalog.ResolveDate(date.DateInput, "UTC"); err != nil {
			return "", "", nil, err
		}
		prefix = date.Local
		folder = date.Local[:4]
		if date.Precision != "year" {
			folder = path.Join(folder, date.Local[:7])
		}
		return prefix, folder, warnings, nil
	case "minute", "second", "subsecond":
		if date.UTC == nil {
			return "", "", nil, fmt.Errorf("known time has no resolved UTC; review timezone or conflict")
		}
		instant, err := time.Parse(time.RFC3339Nano, *date.UTC)
		if err != nil || instant.Year() < 1 || instant.Year() > 9999 {
			return "", "", nil, fmt.Errorf("invalid resolved UTC date")
		}
		instant = instant.UTC()
		clock := instant.Format("15-04-05")
		if date.Precision == "minute" {
			clock = instant.Format("15-04") + "-00"
			warnings = append(warnings, "Seconds 00 are a filename placeholder; source precision remains minute")
		}
		if date.AssumedUTC {
			warnings = append(warnings, "UTC is assumed from the library policy; the source has no offset")
		}
		return instant.Format("2006-01-02") + " - " + clock, path.Join(instant.Format("2006"), instant.Format("2006-01")), warnings, nil
	default:
		return "", "", nil, fmt.Errorf("unsupported date precision")
	}
}

func Build(files []File, options Options) (Plan, error) {
	result := Plan{Items: make([]Item, 0, len(files))}
	if len(files) == 0 || len(files) > MaxFiles || options.BaseBytes < 0 || options.NameBytes < 32 || options.NameBytes > 255 || options.PathBytes < 32 || options.PathBytes > 4096 {
		return result, fmt.Errorf("invalid organization plan bounds")
	}
	if options.Prefix != "" {
		if len(strings.Split(options.Prefix, "/")) > 125 {
			return result, fmt.Errorf("destination prefix exceeds 125 directory components")
		}
		if err := source.Relative(options.Prefix); err != nil {
			return result, err
		}
		for _, part := range strings.Split(options.Prefix, "/") {
			key := CollisionKey(part)
			if key == ".piclib" || key == ".piclib-cache" || key == ".piclib-recovery" || strings.HasPrefix(key, ".piclib-copy-") {
				return result, fmt.Errorf("destination prefix uses a reserved Piclib namespace")
			}
			if len(part) > 255 || strings.TrimRight(part, ". ") != part || reservedName(part) || strings.ContainsAny(part, `<>:"\|?*`) || strings.ContainsFunc(part, unicode.IsControl) {
				return result, fmt.Errorf("destination prefix contains an unsafe or reserved component")
			}
		}
	}
	files = slices.Clone(files)
	ids := map[catalog.ID]bool{}
	repCount := map[string]map[catalog.ID]bool{}
	copyCount := map[catalog.ID]int{}
	for _, file := range files {
		for _, id := range []catalog.ID{file.Photo, file.Version, file.Representation, file.ID, file.Root} {
			if _, err := id.Int64(); err != nil {
				return result, err
			}
		}
		if ids[file.ID] || file.VersionNumber < 1 || file.Revision < 1 || !utf8.ValidString(file.Description) || len(file.Description) > 65536 || file.Signature.Size < 0 || file.Signature.Size > source.MaxBytes {
			return result, fmt.Errorf("invalid or duplicate planned file")
		}
		if err := source.Relative(file.Path); err != nil {
			return result, err
		}
		ids[file.ID] = true
		key := string(file.Photo) + "/" + string(file.Version) + "/" + file.Format
		if repCount[key] == nil {
			repCount[key] = map[catalog.ID]bool{}
		}
		repCount[key][file.Representation] = true
		copyCount[file.Representation]++
	}
	slices.SortFunc(files, func(a, b File) int {
		ai, _ := a.ID.Int64()
		bi, _ := b.ID.Int64()
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	})
	paths := map[string]int{}
	for _, file := range files {
		item := Item{File: file, Warnings: []string{}, Errors: []string{}}
		extension := map[string]string{"jpeg": "jpg", "tiff": "tif", "png": "png", "orf": "orf"}[file.Format]
		if extension == "" {
			item.Errors = append(item.Errors, "Unsupported representation format")
		}
		if file.DateIssue != "" {
			item.Errors = append(item.Errors, "Capture date needs review: "+file.DateIssue)
		}
		prefix, folder, dateWarnings, err := dateParts(file.Date)
		if err != nil {
			item.Errors = append(item.Errors, err.Error())
		}
		item.Warnings = append(item.Warnings, dateWarnings...)
		hasResolvedDate := file.Date.Precision != "" && file.Date.Precision != "unknown"
		human, warnings := description(file.Description, file.Path, hasResolvedDate)
		item.Warnings = append(item.Warnings, warnings...)
		qualifier := ""
		if file.VersionNumber > 1 || options.LabelOriginal {
			qualifier += " - v" + strconv.Itoa(file.VersionNumber)
		}
		key := string(file.Photo) + "/" + string(file.Version) + "/" + file.Format
		if len(repCount[key]) > 1 {
			qualifier += " - r" + string(file.Representation)
		}
		if copyCount[file.Representation] > 1 {
			qualifier += " - copy" + string(file.ID)
		}
		tail := qualifier + " (" + string(file.Photo) + ")." + extension
		directory := path.Join(options.Prefix, folder)
		budget := min(options.NameBytes, options.PathBytes-options.BaseBytes-len(directory)-1)
		if file.Sidecar != nil {
			if err := source.Relative(file.Sidecar.Path); err != nil {
				return result, err
			}
			if file.Sidecar.Signature.Size < 0 || file.Sidecar.Signature.Size > source.MaxBytes {
				return result, fmt.Errorf("invalid sidecar size")
			}
			budget -= 4
		}
		before := human
		for human != "" && len(prefix+" - "+human+tail) > budget {
			runes := []rune(human)
			human = strings.TrimRight(string(runes[:len(runes)-1]), ". ")
		}
		if human == "" {
			item.Errors = append(item.Errors, "Destination path budget cannot fit date, full ID, qualifiers and a nonempty description")
		} else if before != human {
			item.Warnings = append(item.Warnings, "Filename description shortened for destination byte/path limits")
		}
		if len(item.Errors) == 0 {
			item.Destination = path.Join(directory, prefix+" - "+human+tail)
			if file.Sidecar != nil {
				item.SidecarDestination = item.Destination + ".xmp"
				item.Warnings = append(item.Warnings, "Existing full-filename XMP is planned unchanged; catalog overrides are not synchronized into it")
			}
			for _, destination := range []string{item.Destination, item.SidecarDestination} {
				if destination == "" {
					continue
				}
				key := CollisionKey(destination)
				if previous, exists := paths[key]; exists {
					item.Errors = append(item.Errors, "Case/Unicode-equivalent planned destination collision")
					result.Items[previous].Errors = append(result.Items[previous].Errors, "Case/Unicode-equivalent planned destination collision")
				} else {
					paths[key] = len(result.Items)
				}
			}
		}
		bytes := file.Signature.Size
		if file.Sidecar != nil {
			bytes += file.Sidecar.Signature.Size
		}
		if result.RequiredBytes > math.MaxInt64-bytes {
			return result, fmt.Errorf("planned byte total overflow")
		}
		result.RequiredBytes += bytes
		result.Items = append(result.Items, item)
	}
	return result, nil
}
