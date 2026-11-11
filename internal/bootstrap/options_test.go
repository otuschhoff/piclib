package bootstrap

import (
	"bytes"
	"errors"
	"flag"
	"testing"
)

func TestParse(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want Options
		fail bool
	}{
		{name: "desktop"},
		{name: "version", args: []string{"--version"}, want: Options{Version: true}},
		{name: "smoke", args: []string{"--smoke-test"}, want: Options{SmokeTest: true}},
		{name: "conflicting flags", args: []string{"--version", "--smoke-test"}, fail: true},
		{name: "unknown flag", args: []string{"--server"}, fail: true},
		{name: "positional argument", args: []string{"library"}, fail: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			got, err := Parse(test.args, &output)
			if (err != nil) != test.fail {
				t.Fatalf("Parse() error = %v, want failure %v", err, test.fail)
			}
			if !test.fail && got != test.want {
				t.Fatalf("Parse() = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestHelp(t *testing.T) {
	var output bytes.Buffer
	_, err := Parse([]string{"--help"}, &output)
	if !errors.Is(err, flag.ErrHelp) || output.Len() == 0 {
		t.Fatalf("help: output %q, error %v", output.String(), err)
	}
}
