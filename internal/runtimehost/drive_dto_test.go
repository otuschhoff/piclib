package runtimehost

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/drivesync"
)

func TestDriveDTOsAreExplicitFlatSafeContracts(t *testing.T) {
	var check func(reflect.Type)
	check = func(typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Struct:
			for i := range typ.NumField() {
				f := typ.Field(i)
				if f.Anonymous || f.Tag.Get("json") == "-" || strings.Contains(f.Tag.Get("json"), ",omitempty") {
					t.Fatalf("hidden/optional/embedded UI field %s.%s", typ.Name(), f.Name)
				}
				check(f.Type)
			}
		case reflect.Slice:
			check(typ.Elem())
		case reflect.String, reflect.Bool, reflect.Int, reflect.Float64:
		default:
			t.Fatalf("unsafe UI contract kind %s in %s", typ.Kind(), typ)
		}
	}
	check(reflect.TypeFor[DriveStatusDTO]())
	check(reflect.TypeFor[DriveApplyCommand]())
	p := drivesync.Plan{Bytes: math.MaxInt64, ProcessedBytes: math.MaxInt64, Actor: catalog.Principal{Hash: "secret-canary"}, Progress: map[string]drivesync.Progress{"secret-canary": {Intent: "secret-canary"}}}
	data, err := json.Marshal(drivePlanView(p))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-canary") || !strings.Contains(string(data), `"bytes":"9223372036854775807"`) {
		t.Fatalf("unsafe plan JSON %s", data)
	}
	if strings.Contains(string(data), "null") {
		t.Fatalf("nullable UI JSON %s", data)
	}
}
