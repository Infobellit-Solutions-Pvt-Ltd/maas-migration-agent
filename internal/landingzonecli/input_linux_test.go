package landingzonecli

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Exercise a real inherited fd 0; an in-memory io.Pipe does not reproduce its
// blocking-read behavior. No Terraform, provider or external network is involved.
func TestStandardInputCancellation(t *testing.T) {
	if os.Getenv("MAAS_TEST_STDIN_CHILD") == "1" {
		input, release, err := pollableInput(os.Stdin)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stop := closeOnCancel(ctx, input)
		defer stop()
		go func() { time.Sleep(25 * time.Millisecond); cancel() }()
		if _, err := bufio.NewReader(input).ReadString('\n'); err == nil || ctx.Err() == nil {
			t.Fatal("canceled inherited stdin did not release read")
		}
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStandardInputCancellation$")
	child.Env = append(os.Environ(), "MAAS_TEST_STDIN_CHILD=1")
	writer, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("inherited stdin cancellation failed: %v %s", err, output)
	}
}
func TestNamedPipeDiagramRejectedWithoutBlocking(t *testing.T) {
	path := design(t)
	diagram := filepath.Join(filepath.Dir(path), "diagram-option1.svg")
	if err := os.Remove(diagram); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(diagram, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPreview(t.Context(), path, 64<<20); err == nil {
		t.Fatal("nonregular diagram accepted")
	}
}
