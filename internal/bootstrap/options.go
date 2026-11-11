package bootstrap

import (
	"flag"
	"fmt"
	"io"
)

const Version = "0.0.0-phase00"

type Options struct {
	Version   bool
	SmokeTest bool
}

func Parse(args []string, output io.Writer) (Options, error) {
	var options Options
	flags := flag.NewFlagSet("piclib", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.BoolVar(&options.Version, "version", false, "print the bootstrap version")
	flags.BoolVar(&options.SmokeTest, "smoke-test", false, "verify frontend readiness and exit (requires a graphical session)")
	if err := flags.Parse(args); err != nil {
		return Options{}, err
	}
	if flags.NArg() != 0 {
		return Options{}, fmt.Errorf("unexpected positional arguments: %v", flags.Args())
	}
	if options.Version && options.SmokeTest {
		return Options{}, fmt.Errorf("--version and --smoke-test cannot be combined")
	}
	return options, nil
}
