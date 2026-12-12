package capture

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

func trimIncompleteRune(b []byte) []byte {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}
			break
		}
	}
	return b
}

// TextBody: truncated means b is only the start of the body.
func TextBody(b []byte, ct string, truncated bool) (string, bool) {
	ct = strings.ToLower(ct)
	if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "font/") || strings.HasPrefix(ct, "audio/") ||
		strings.HasPrefix(ct, "video/") || strings.Contains(ct, "octet-stream") || strings.Contains(ct, "woff") {
		return "", true
	}
	if truncated {
		b = trimIncompleteRune(b)
	}
	if !utf8.Valid(b) {
		return "", true
	}
	return string(b), false
}

// BodyBuffer keeps the first max bytes written to it and counts the total.
type BodyBuffer struct {
	buf   bytes.Buffer
	max   int
	total int64
}

func (c *BodyBuffer) Write(p []byte) (int, error) {
	c.total += int64(len(p))
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func NewBodyBuffer(max int) *BodyBuffer { return &BodyBuffer{max: max} }

// Bytes returns what was kept.
func (c *BodyBuffer) Bytes() []byte { return c.buf.Bytes() }

// Total is the number of bytes written, kept or not.
func (c *BodyBuffer) Total() int64 { return c.total }

// Truncated reports whether some of the bytes were not kept.
func (c *BodyBuffer) Truncated() bool { return c.total > int64(c.buf.Len()) }
