// Package limit caps how much is written.
package limit

import "io"

// Writer passes on the first Left bytes written to it. A write past them
// sets Over and fails with Err. With no Err the rest is dropped.
type Writer struct {
	W    io.Writer
	Left int64
	Err  error
	Over bool
}

func (l *Writer) Write(p []byte) (int, error) {
	fits := p[:min(int64(len(p)), l.Left)]
	n, err := l.W.Write(fits)
	l.Left -= int64(n)
	if err != nil || len(fits) == len(p) {
		return n, err
	}
	l.Over = true
	if l.Err != nil {
		return n, l.Err
	}
	return len(p), nil
}
