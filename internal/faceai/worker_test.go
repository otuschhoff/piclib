package faceai

import (
	"bytes"
	"context"
	"testing"
)

func TestIPCOutputBudgetIsExact(t *testing.T) {
	output := &boundedOutput{limit: 32}
	if n, err := output.Write(make([]byte, 32)); err != nil || n != 32 {
		t.Fatal(n, err)
	}
	if n, err := output.Write([]byte{1}); err == nil || n != 0 || output.Len() != 32 {
		t.Fatal("output limit not enforced exactly", n, err)
	}
	if _, err := (Process{}).Analyze(context.Background(), Request{JPEG: make([]byte, 8<<20+1)}); err == nil {
		t.Fatal("process input budget ignored")
	}
}

func TestCalibrationRejectsIncompleteResearchSets(t *testing.T) {
	if _, err := Calibrate(context.Background(), nil, []CalibrationSample{}); err == nil {
		t.Fatal("empty calibration accepted")
	}
	if _, err := Calibrate(context.Background(), nil, make([]CalibrationSample, 103)); err == nil {
		t.Fatal("calibration identity budget ignored")
	}
}

func TestBoundedOutputPreservesPriorBytesOnOverflow(t *testing.T) {
	output := &boundedOutput{limit: 4}
	if _, err := output.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write([]byte("bad")); err == nil || !bytes.Equal(output.Bytes(), []byte("ok")) {
		t.Fatal("overflow changed prior output", err)
	}
}
