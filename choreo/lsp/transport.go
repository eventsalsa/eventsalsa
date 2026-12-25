package lsp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	maxHeaderBytes  = 8192
	maxPayloadBytes = 8 << 20 // 8 MiB
)

// ReadMessage reads a single Content-Length framed JSON-RPC 2.0 payload from r.
func ReadMessage(r *bufio.Reader) ([]byte, error) {
	contentLength := -1
	headerBytes := 0

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && line == "" && headerBytes == 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("read lsp header: %w", err)
		}
		headerBytes += len(line)
		if headerBytes > maxHeaderBytes {
			return nil, fmt.Errorf("lsp header block exceeds %d bytes", maxHeaderBytes)
		}

		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			break
		}
		key, val, parseErr := parseHeaderLine(trimmed)
		if parseErr != nil {
			return nil, parseErr
		}
		if strings.EqualFold(key, "Content-Length") {
			n, convErr := strconv.Atoi(val)
			if convErr != nil || n < 0 || n > maxPayloadBytes {
				return nil, fmt.Errorf("invalid Content-Length %q", val)
			}
			contentLength = n
		}
	}

	if contentLength < 0 {
		return nil, errors.New("missing Content-Length header")
	}

	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("read lsp body (%d bytes): %w", contentLength, err)
	}
	return payload, nil
}

func parseHeaderLine(trimmed string) (key, val string, err error) {
	colon := strings.IndexByte(trimmed, ':')
	if colon < 0 {
		return "", "", fmt.Errorf("malformed lsp header line %q: missing colon", trimmed)
	}
	key = strings.TrimSpace(trimmed[:colon])
	if key == "" {
		return "", "", fmt.Errorf("malformed lsp header line %q: empty header name", trimmed)
	}
	return key, strings.TrimSpace(trimmed[colon+1:]), nil
}

// WriteMessage writes a single Content-Length framed JSON-RPC 2.0 payload to w.
func WriteMessage(w io.Writer, payload []byte) error {
	if len(payload) > maxPayloadBytes {
		return fmt.Errorf("lsp payload (%d bytes) exceeds maximum %d bytes", len(payload), maxPayloadBytes)
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(payload)); err != nil {
		return fmt.Errorf("write lsp header: %w", err)
	}
	if _, err := w.Write(payload); err != nil {
		return fmt.Errorf("write lsp body: %w", err)
	}
	return nil
}
