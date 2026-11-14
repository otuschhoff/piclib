package catalog

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestExifKeywordsPreservesEmptyAuthorityAndInvalidSourceForReview(t *testing.T) {
	for _, scenario := range []struct {
		name             string
		value            json.RawMessage
		want             []string
		present, invalid bool
	}{
		{name: "explicit_empty", value: json.RawMessage(`[]`), want: []string{}, present: true},
		{name: "absent_null", value: json.RawMessage(`null`), present: false},
		{name: "normalized_collision", value: json.RawMessage(`["Café","Café","Straße","STRASSE"]`), want: []string{"Café", "Straße"}, present: true},
		{name: "invalid_requires_review_not_partial_promotion", value: json.RawMessage(`["valid","invalid\n"]`), want: []string{"valid", "invalid\n"}, present: true, invalid: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			labels, present := exifKeywords(map[string]json.RawMessage{"XMP:Subject": scenario.value})
			if present != scenario.present || !slices.Equal(labels, scenario.want) {
				t.Fatal(labels, present)
			}
			if !present {
				return
			}
			raw, err := json.Marshal(labels)
			if err != nil {
				t.Fatal(err)
			}
			_, err = tagStrings(raw)
			if (err != nil) != scenario.invalid {
				t.Fatal("invalid source was silently promoted or explicit empty lost", err)
			}
		})
	}
}
