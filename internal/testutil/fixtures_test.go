package testutil

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestFixture(t *testing.T) {
	path := Fixture(t, "bootstrap.svg")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatal("read-only fixture is writable")
	}
	data, expected, err := fixtureBytes("bootstrap.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<svg") {
		t.Fatal("fixture is not the expected synthetic image")
	}
	if err := VerifySHA256(path, expected); err != nil {
		t.Fatal(err)
	}
}

func TestWritableFixtureIsIsolated(t *testing.T) {
	source := Fixture(t, "bootstrap.svg")
	copy := WritableFixture(t, "bootstrap.svg")
	if source == copy {
		t.Fatal("writable fixture aliases protected source")
	}
	_, digest, err := fixtureBytes("bootstrap.svg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copy, []byte("deliberately changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifySHA256(copy, digest); err == nil {
		t.Fatal("fixture mutation was not detected")
	}
	if err := VerifySHA256(source, digest); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidFixture(t *testing.T) {
	for _, name := range []string{"../bootstrap.svg", "/bootstrap.svg", "missing.orf", "manifest.json", ""} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := fixtureBytes(name); err == nil {
				t.Fatalf("fixture %q unexpectedly accepted", name)
			}
		})
	}
	if err := VerifySHA256("missing-fixture", ""); err == nil {
		t.Fatal("missing fixture was not reported")
	}
}

func TestEveryFixtureIsVerified(t *testing.T) {
	entries, err := fixtures.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "manifest.json" {
			continue
		}
		if _, _, err := fixtureBytes(entry.Name()); err != nil {
			t.Errorf("unverified fixture %q: %v", entry.Name(), err)
		}
	}
}

func TestFixtureCleanupRejectsMutation(t *testing.T) {
	const probe = "PICLIB_FIXTURE_MUTATION_PROBE"
	if os.Getenv(probe) == "1" {
		path := Fixture(t, "bootstrap.svg")
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("deliberately changed"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	command := exec.Command(os.Args[0], "-test.run=^TestFixtureCleanupRejectsMutation$")
	command.Env = append(os.Environ(), probe+"=1")
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "read-only fixture was changed") {
		t.Fatalf("fixture cleanup did not fail the isolated mutation test: %v\n%s", err, output)
	}
}
