package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func TestAnonymousStatisticsMetricsMatchWireFields(t *testing.T) {
	data, err := json.Marshal(runtimehost.StatisticsCategoryDTO{})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	fields := jsonFields(reflect.TypeFor[runtimehost.StatisticsCategoryDTO]())
	if len(fields) != len(wire) {
		t.Fatalf("generated %d fields for %d wire fields", len(fields), len(wire))
	}
	for _, field := range fields {
		name := field.Tag.Get("json")
		if name == "" || wire[name] == nil {
			t.Fatalf("generated field %q is not present on the wire", name)
		}
	}
}
