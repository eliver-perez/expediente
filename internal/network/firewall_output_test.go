package network

import (
	"context"
	"os"
	"testing"
)

func TestAID14FirewallProbeDrainsExcessOutput(t *testing.T) {
	t.Setenv("AIDEX_FIREWALL_OUTPUT_TEST", "1")
	out, err := probe(context.Background(), os.Args[0], "-test.run=^TestStage4ProbeChild$")
	if err == nil || len(out) != 32768 {
		t.Fatal("invalid diagnostic capture", len(out), err)
	}
}

func TestStage4ProbeChild(t *testing.T) {
	if os.Getenv("AIDEX_FIREWALL_OUTPUT_TEST") == "1" {
		_, _ = os.Stdout.Write(make([]byte, 2<<20))
		os.Exit(0)
	}
}
