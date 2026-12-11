package processoutput

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

type plainReader struct{ io.Reader }

func TestAID14CopyPaths(t *testing.T) {
	src := bytes.Repeat([]byte("x"), 1<<20)
	for _, r := range []io.Reader{plainReader{bytes.NewReader(src)}, bytes.NewReader(src)} {
		c := &Capture{Limit: 32768}
		if _, ok := any(c).(io.ReaderFrom); ok {
			t.Fatal("unbounded ReadFrom exposed")
		}
		if n, err := io.Copy(c, r); err != nil || n != int64(len(src)) || !c.Exceeded || !bytes.Equal(c.Bytes(), src[:c.Limit]) {
			t.Fatalf("copy %T: n=%d err=%v", r, n, err)
		}
	}
}

func TestAID14ProcessPipes(t *testing.T) {
	if os.Getenv("AIDEX_OUTPUT_CHILD") == "1" {
		block := bytes.Repeat([]byte("a"), 65536)
		for i := 0; i < 128; i++ {
			if _, err := os.Stdout.Write(block); err != nil {
				os.Exit(2)
			}
			if _, err := os.Stderr.Write(block); err != nil {
				os.Exit(3)
			}
		}
		os.Exit(0)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAID14ProcessPipes$")
	cmd.Env = append(os.Environ(), "AIDEX_OUTPUT_CHILD=1")
	stdout, stderr := &Capture{Limit: 32768}, &Capture{Limit: 16384}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil || !cmd.ProcessState.Success() {
		t.Fatal("process did not exit and drain", err)
	}
	for _, c := range []*Capture{stdout, stderr} {
		if len(c.Bytes()) != c.Limit || !c.Exceeded {
			t.Fatal("capture exceeded or lost limit")
		}
	}
}
