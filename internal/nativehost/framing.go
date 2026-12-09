// Package nativehost is the browser side of rdl: the native messaging host
// the rdl browser extension talks to (`rdl native-host`), and the host
// manifests that register it with Chrome, Edge, Brave, Chromium and Firefox
// (`rdl browser install`).
//
// The browser starts the host and talks to it over stdin/stdout with
// length-prefixed JSON messages. No network port is opened. The host passes
// an allowlisted set of commands to the running service with the user role
// (never the owner), as "browser:<name>".
package nativehost

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// MaxMessage is the largest message accepted from the browser and the
// largest answer sent back (Chrome refuses answers over 1 MB).
const MaxMessage = 1 << 20

// ErrTooLarge means a message is over MaxMessage.
var ErrTooLarge = errors.New("native message larger than 1 MB")

// ReadMessage reads one message: a 4-byte little-endian length (the
// native byte order on every platform rdl supports) and that many bytes of
// JSON. It returns io.EOF when the browser closed the pipe between
// messages and io.ErrUnexpectedEOF when it closed it in the middle of one.
func ReadMessage(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(hdr[:])
	if n > MaxMessage {
		return nil, fmt.Errorf("%w (%d bytes)", ErrTooLarge, n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf, nil
}

// WriteMessage writes one message (length and body in a single Write).
func WriteMessage(w io.Writer, body []byte) error {
	if len(body) > MaxMessage {
		return ErrTooLarge
	}
	buf := make([]byte, 4+len(body))
	binary.LittleEndian.PutUint32(buf, uint32(len(body)))
	copy(buf[4:], body)
	_, err := w.Write(buf)
	return err
}
