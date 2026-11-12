package relay

import "io"

// CopyStreamSource is separate from io.WriterTo/ReaderFrom: a pinned owner
// opts in explicitly and every destination keeps its ordinary Write path.
// onRead counts consumed source bytes, including a failed destination write.
func CopyStreamSource(dst io.Writer, src io.Reader, onRead func(int)) (int64, error, bool) {
	if source, ok := src.(interface {
		CopyStreamTo(io.Writer, func(int)) (int64, error, bool)
	}); ok {
		return source.CopyStreamTo(dst, onRead)
	}
	return 0, nil, false
}

type checkedStreamWriter struct {
	io.Writer
	check func() error
}

func (w checkedStreamWriter) Write(b []byte) (int, error) {
	if w.check != nil {
		if err := w.check(); err != nil {
			return 0, err
		}
	}
	return w.Writer.Write(b)
}

func (c *WorkerIO) CopyStreamTo(dst io.Writer, onRead func(int)) (int64, error, bool) {
	if c.Check != nil {
		if err := c.Check(); err != nil {
			return 0, err, true
		}
	}
	return CopyStreamSource(checkedStreamWriter{Writer: dst, check: c.Check}, c.Conn, onRead)
}
