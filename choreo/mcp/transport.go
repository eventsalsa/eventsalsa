package mcp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
)

const maxMessageBytes = 16 << 20 // 16 MiB

// ReadMessage reads a single newline-delimited JSON-RPC 2.0 payload from r, skipping blank lines.
// Unlike bufio.Scanner, it accepts payloads up to maxMessageBytes without a 64 KiB token ceiling.
func ReadMessage(r *bufio.Reader) ([]byte, error) {
	for {
		var buf []byte
		for {
			frag, isPrefix, err := r.ReadLine()
			if err != nil {
				if errors.Is(err, io.EOF) && len(buf) == 0 {
					return nil, io.EOF
				}
				return nil, fmt.Errorf("read mcp message: %w", err)
			}
			if len(buf)+len(frag) > maxMessageBytes {
				return nil, fmt.Errorf("mcp message exceeds maximum %d bytes", maxMessageBytes)
			}
			buf = append(buf, frag...)
			if !isPrefix {
				break
			}
		}
		trimmed := bytes.TrimSpace(buf)
		if len(trimmed) == 0 {
			continue
		}
		return trimmed, nil
	}
}

// WriteMessage writes a single newline-delimited JSON-RPC 2.0 payload to w.
func WriteMessage(w io.Writer, payload []byte) error {
	if len(payload) > maxMessageBytes {
		return fmt.Errorf("mcp payload (%d bytes) exceeds maximum %d bytes", len(payload), maxMessageBytes)
	}
	if _, err := w.Write(payload); err != nil {
		return fmt.Errorf("write mcp message: %w", err)
	}
	if _, err := w.Write([]byte{'\n'}); err != nil {
		return fmt.Errorf("write mcp newline: %w", err)
	}
	return nil
}
