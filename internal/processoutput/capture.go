// Package processoutput captures a bounded prefix while continuing to drain
// child pipes. Only Write is exposed to io.Copy, including its optimized paths.
package processoutput

import "bytes"

type Capture struct {
	buffer   bytes.Buffer
	Limit    int
	Exceeded bool
}

func (c *Capture) Write(p []byte) (int, error) {
	n := min(len(p), c.Limit-c.buffer.Len())
	c.buffer.Write(p[:n])
	if n < len(p) {
		c.Exceeded = true
	}
	return len(p), nil
}

func (c *Capture) Bytes() []byte { return c.buffer.Bytes() }
