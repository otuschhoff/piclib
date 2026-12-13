package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/otuschhoff/piclib/internal/faceai"
)

func main() {
	dir := flag.String("assets", "", "private verified optional-AI asset directory")
	consent := flag.Bool("download", false, "explicitly download pinned licensed CPU runtime/models for local testing")
	fixtures := flag.String("fixtures", "", "private CC BY 4.0 Face Research Lab London v5 research fixture cache")
	fixtureConsent := flag.Bool("download-fixtures", false, "explicitly download consented research fixture archives for local calibration only; not redistribution")
	calibrate := flag.Bool("calibrate", false, "measure thresholds on identity-disjoint train/holdout research photographs")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "explicit -assets directory required")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	verify := func() error {
		if *consent {
			return faceai.Install(ctx, *dir, true, true)
		}
		return faceai.Verify(*dir, true)
	}
	if err := verify(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Verified pinned CPU runtime, detector, recognizer and licenses.") //nolint:forbidigo // intentional CLI tool stdout confirmation
	if *calibrate {
		if *fixtures == "" {
			fmt.Fprintln(os.Stderr, "explicit -fixtures directory required")
			os.Exit(1)
		}
		samples, err := loadFixtures(ctx, *fixtures, *fixtureConsent)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		network, err := faceai.Open(*dir, true)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		report, err := faceai.Calibrate(ctx, network, samples)
		closeErr := network.Close()
		if encodeErr := json.NewEncoder(os.Stdout).Encode(report); encodeErr != nil {
			fmt.Fprintln(os.Stderr, encodeErr)
			os.Exit(1)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if closeErr != nil {
			fmt.Fprintln(os.Stderr, closeErr)
			os.Exit(1)
		}
	}
}
