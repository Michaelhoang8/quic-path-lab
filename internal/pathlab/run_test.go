package pathlab

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRealQUICProfiles(t *testing.T) {
	if testing.Short() {
		t.Skip("actual UDP/TLS integration suite")
	}
	for _, profile := range Profiles() {
		t.Run(profile.ID, func(t *testing.T) {
			root := t.TempDir()
			result, err := Run(context.Background(), profile, filepath.Join(root, "private"), filepath.Join(root, "public"), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Passed {
				t.Fatalf("failed gates: %+v", result.Assertions)
			}
			if len(result.Traces) != 2 {
				t.Fatal("expected actual client and server qlog")
			}
		})
	}
}

func TestRunnerRejectsModifiedProfileBeforeOpeningSockets(t *testing.T) {
	profile, _ := FindProfile("delay")
	profile.DelayMS = 1000000
	if _, err := Run(context.Background(), profile, "", "", nil); err == nil {
		t.Fatal("modified unbounded configuration accepted")
	}
}

func TestFixtureChecksumsMatchIndependentPython(t *testing.T) {
	expected := []string{
		"743cdf7849dc6ffdc775371adb60313afb6ecb74e2a8ef22f63c8d419e0b36ec", "b3e2dd2443c6025f590ef29b1be69e7938ee514392e84d20a0dba06b31a774ca", "7627fd947c6a45bfb458b663398a9251ae9c44247fe01194d7b393aed5faca1e",
	}
	for i, want := range expected {
		if got := hashBytes(fixtureData(i+1, StreamBytes)); got != want {
			t.Fatalf("fixture %d: %s", i+1, got)
		}
	}
}

func TestRealTLSAndNegotiatedStreamLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("actual QUIC boundary checks")
	}
	result, err := RunBoundaryDrills(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, passed := range result.Checks {
		if !passed {
			t.Errorf("%s failed", name)
		}
	}
	if len(result.Checks) != 6 {
		t.Fatal("incomplete boundary drills")
	}
}
