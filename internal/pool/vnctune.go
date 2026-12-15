package pool

import (
	"bufio"
	"encoding/binary"
	"io"
)

// TuneVNC copies a VNC viewer's messages from viewer to server, changing the
// JPEG quality and compression level its SetEncodings asks for to enc's: a
// pool's desktop is a WAN away, where a frame's bytes cost more than the
// runner's CPU to make them smaller, and every viewer (the app's noVNC, the
// native app's, the phone's) gets the same. It expects the agents' Xvnc's
// handshake, version 3.8 with security type None; a message it doesn't know
// ends the rewriting, and everything after goes through as it is.
func TuneVNC(server io.Writer, viewer io.Reader, enc VNCEncodings) error {
	r := bufio.NewReaderSize(viewer, 32<<10)
	pass := func() error {
		_, err := io.Copy(server, r)
		return err
	}
	fwd := func(n int) ([]byte, error) {
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		_, err := server.Write(b)
		return b, err
	}
	// ProtocolVersion, then the security type and ClientInit.
	v, err := fwd(12)
	if err != nil {
		return err
	}
	if string(v) != "RFB 003.008\n" {
		return pass()
	}
	sec, err := fwd(1)
	if err != nil {
		return err
	}
	if sec[0] != 1 {
		return pass()
	}
	if _, err := fwd(1); err != nil {
		return err
	}
	for {
		t, err := r.Peek(1)
		if err != nil {
			return err
		}
		switch t[0] {
		case 0: // SetPixelFormat
			_, err = fwd(20)
		case 2: // SetEncodings
			var h []byte
			if h, err = readN(r, 4); err != nil {
				return err
			}
			n := int(binary.BigEndian.Uint16(h[2:]))
			var body []byte
			if body, err = readN(r, 4*n); err != nil {
				return err
			}
			_, err = server.Write(append(h, tuneEncodings(body, enc)...))
		case 3: // FramebufferUpdateRequest
			_, err = fwd(10)
		case 4: // KeyEvent
			_, err = fwd(8)
		case 5: // PointerEvent
			_, err = fwd(6)
		case 6: // ClientCutText
			var h []byte
			if h, err = fwd(8); err == nil {
				n := binary.BigEndian.Uint32(h[4:])
				if int32(n) < 0 { // extended clipboard
					n = -n
				}
				_, err = io.CopyN(server, r, int64(n))
			}
		default:
			return pass()
		}
		if err != nil {
			return err
		}
	}
}

func readN(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

// tuneEncodings replaces the quality and compression pseudo-encodings in a
// SetEncodings list, keeping its length: never a better quality or a lighter
// compression than the viewer asked for (a small view asks for less).
func tuneEncodings(body []byte, enc VNCEncodings) []byte {
	for i := 0; i+4 <= len(body); i += 4 {
		e := int32(binary.BigEndian.Uint32(body[i:]))
		switch {
		case e >= encQuality0 && e <= encQuality0+9:
			binary.BigEndian.PutUint32(body[i:], uint32(min(e, encQuality0+int32(enc.Quality))))
		case e >= encCompress0 && e <= encCompress0+9:
			binary.BigEndian.PutUint32(body[i:], uint32(max(e, encCompress0+int32(enc.Compress))))
		}
	}
	return body
}
