package geography

import "testing"

func TestLookup(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		lat, lon float64
		country  string
		city     string
	}{
		{name: "central Paris", lat: 48.85341, lon: 2.3488, country: "France", city: "Paris"},
		{name: "remote Australian land", lat: -25.3, lon: 130, country: "Australia"},
		{name: "open ocean at zero coordinates", lat: 0, lon: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			country, city, err := Lookup(tt.lat, tt.lon)
			if err != nil || country != tt.country || city != tt.city {
				t.Fatalf("got (%q, %q, %v); want (%q, %q, nil)", country, city, err, tt.country, tt.city)
			}
		})
	}
}
