package landingzonecli

import (
	"io"
	"os"
	"syscall"
)

// pollableInput gives the Linux CLI its own open file description. Opening it
// nonblocking lets Go's poller release a pending read on Close, without changing
// the inherited stdin/shell flags. Injected readers keep their documented ownership.
func pollableInput(input io.ReadCloser) (io.ReadCloser, func(), error) {
	file, ok := input.(*os.File)
	if !ok || file != os.Stdin {
		return input, func() {}, nil
	}
	owned, err := os.OpenFile("/dev/stdin", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, ErrInput
	}
	return owned, func() { _ = owned.Close() }, nil
}

// Avoid consuming bytes from the next wizard phase when stdin is piped/pasted.
// Forms are tiny and bounded, so reading up to a newline one byte at a time is cheap.
type lineInput struct{ io.Reader }

func (r lineInput) Read(p []byte) (int, error) { return r.Reader.Read(p[:min(len(p), 1)]) }
