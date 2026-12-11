package extraction

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestAID14ExtractorOutputAndCancellation(t *testing.T) {
	for _, stream := range []string{"stdout", "stderr", "wait"} {
		t.Run(stream, func(t *testing.T) {
			// Options.run supplies its own environment. Pass the helper's mode
			// in its arguments so this exercise follows the production entry point.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if stream == "wait" {
				time.AfterFunc(150*time.Millisecond, cancel)
			}
			_, err := Defaults().run(ctx, 5, 4096, os.Args[0], t.TempDir(), "-test.run=^TestStage4ExtractorChild$", "--", stream)
			if err == nil {
				t.Fatal("oversized output or cancellation accepted")
			}
			if stream == "wait" && ctx.Err() != context.Canceled {
				t.Fatal("cancellation did not stop child")
			}
		})
	}
}

func TestStage4ExtractorChild(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "stdout":
		_, _ = os.Stdout.Write(make([]byte, 2<<20))
	case "stderr":
		_, _ = os.Stderr.Write(make([]byte, 2<<20))
	case "wait":
		time.Sleep(30 * time.Second)
	default:
		os.Exit(1)
	}
	os.Exit(0)
}
