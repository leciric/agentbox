package pool

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// A VNC client just able to time a desktop as a viewer sees it (Bench): it
// shakes hands, asks for the whole screen, and moves the pointer, skipping
// over each update's rectangles without drawing them.

// RFB encodings.
const (
	encRaw      int32 = 0
	encCopyRect int32 = 1
	encTight    int32 = 7
	encZRLE     int32 = 16
	encCursor   int32 = -239
	encDesktop  int32 = -223
	encLastRect int32 = -224
	encExtSize  int32 = -308
	// encQuality0 is JPEG quality level 0; 9 is encQuality0+9.
	encQuality0 int32 = -32
	// encCompress0 is compression level 0; 9 is encCompress0+9.
	encCompress0 int32 = -256
)

// VNCEncodings is what a viewer asks a VNC server for, in order, with the
// JPEG quality (0-9) and compression level (0-9) Tight uses.
type VNCEncodings struct {
	Quality, Compress int
}

// NoVNCDefault is what noVNC asks for when the app sets nothing: quality 6,
// compression 2.
var NoVNCDefault = VNCEncodings{Quality: 6, Compress: 2}

// PoolVNC is what the daemon has a pool desktop's viewer ask for.
var PoolVNC = VNCEncodings{Quality: 5, Compress: 6}

func (e VNCEncodings) list() []int32 {
	return []int32{encCopyRect, encTight, encZRLE, encRaw,
		encQuality0 + int32(e.Quality), encCompress0 + int32(e.Compress),
		encLastRect}
}

// rfb is a VNC connection after its handshake.
type rfb struct {
	conn   net.Conn
	r      *bufio.Reader
	w, h   int
	bpp    int // bytes per pixel
	tpixel int // bytes per pixel in Tight: 3 for 24-bit true colour
	read   int64
}

func (c *rfb) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

func (c *rfb) full(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(c, b)
	return b, err
}

func (c *rfb) skip(n int64) error {
	_, err := io.CopyN(io.Discard, c, n)
	return err
}

// rfbOpen shakes hands as version 3.8 with no authentication, as the
// agents' Xvnc takes, and asks for enc.
func rfbOpen(conn net.Conn, enc VNCEncodings) (*rfb, error) {
	c := &rfb{conn: conn, r: bufio.NewReaderSize(conn, 64<<10)}
	if _, err := c.full(12); err != nil {
		return nil, fmt.Errorf("the VNC server's version: %w", err)
	}
	if _, err := io.WriteString(conn, "RFB 003.008\n"); err != nil {
		return nil, err
	}
	n, err := c.full(1)
	if err != nil {
		return nil, err
	}
	if n[0] == 0 {
		return nil, errors.New("the VNC server refused the connection")
	}
	types, err := c.full(int(n[0]))
	if err != nil {
		return nil, err
	}
	none := false
	for _, t := range types {
		none = none || t == 1
	}
	if !none {
		return nil, errors.New("the VNC server wants a password")
	}
	// Security type None, then ClientInit: shared.
	if _, err := conn.Write([]byte{1, 1}); err != nil {
		return nil, err
	}
	if res, err := c.full(4); err != nil || binary.BigEndian.Uint32(res) != 0 {
		return nil, fmt.Errorf("the VNC server's security result: %v", err)
	}
	init, err := c.full(24)
	if err != nil {
		return nil, err
	}
	c.w, c.h = int(binary.BigEndian.Uint16(init[0:])), int(binary.BigEndian.Uint16(init[2:]))
	if err := c.skip(int64(binary.BigEndian.Uint32(init[20:]))); err != nil {
		return nil, err
	}
	// 32 bits a pixel, 24 of colour: Tight then sends three bytes a pixel.
	pf := []byte{0, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0}
	c.bpp, c.tpixel = 4, 3
	list := enc.list()
	msg := make([]byte, 4+4*len(list))
	msg[0] = 2
	binary.BigEndian.PutUint16(msg[2:], uint16(len(list)))
	for i, e := range list {
		binary.BigEndian.PutUint32(msg[4+4*i:], uint32(e))
	}
	if _, err := conn.Write(append(pf, msg...)); err != nil {
		return nil, err
	}
	return c, nil
}

// request asks for an update of the whole screen.
func (c *rfb) request(incremental bool) error {
	msg := make([]byte, 10)
	msg[0] = 3
	if incremental {
		msg[1] = 1
	}
	binary.BigEndian.PutUint16(msg[6:], uint16(c.w))
	binary.BigEndian.PutUint16(msg[8:], uint16(c.h))
	_, err := c.conn.Write(msg)
	return err
}

// pointer moves the pointer to x, y, and asks for what changed.
func (c *rfb) pointer(x, y int) error {
	msg := make([]byte, 6, 16)
	msg[0] = 5
	binary.BigEndian.PutUint16(msg[2:], uint16(x))
	binary.BigEndian.PutUint16(msg[4:], uint16(y))
	req := make([]byte, 10)
	req[0], req[1] = 3, 1
	binary.BigEndian.PutUint16(req[6:], uint16(c.w))
	binary.BigEndian.PutUint16(req[8:], uint16(c.h))
	_, err := c.conn.Write(append(msg, req...))
	return err
}

// update reads the server's messages until a framebuffer update, which it
// reads to its end, answering how many rectangles it had. One that comes
// later than until is an error.
func (c *rfb) update(until time.Time) (rects int, err error) {
	_ = c.conn.SetReadDeadline(until)
	defer func() { _ = c.conn.SetReadDeadline(time.Time{}) }()
	for {
		t, err := c.full(1)
		if err != nil {
			return 0, err
		}
		switch t[0] {
		case 0:
			return c.rects()
		case 1: // colour map
			h, err := c.full(5)
			if err != nil {
				return 0, err
			}
			if err := c.skip(6 * int64(binary.BigEndian.Uint16(h[3:]))); err != nil {
				return 0, err
			}
		case 2: // bell
		case 3: // cut text
			h, err := c.full(7)
			if err != nil {
				return 0, err
			}
			if err := c.skip(int64(binary.BigEndian.Uint32(h[3:]))); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("the VNC server sent message %d", t[0])
		}
	}
}

func (c *rfb) rects() (int, error) {
	h, err := c.full(3)
	if err != nil {
		return 0, err
	}
	n := int(binary.BigEndian.Uint16(h[1:]))
	pixels := 0
	for i := 0; i < n || n == 0xffff; i++ {
		r, err := c.full(12)
		if err != nil {
			return pixels, err
		}
		w, hh := int(binary.BigEndian.Uint16(r[4:])), int(binary.BigEndian.Uint16(r[6:]))
		enc := int32(binary.BigEndian.Uint32(r[8:]))
		switch enc {
		case encRaw:
			err = c.skip(int64(w * hh * c.bpp))
		case encCopyRect:
			err = c.skip(4)
		case encZRLE:
			var l []byte
			if l, err = c.full(4); err == nil {
				err = c.skip(int64(binary.BigEndian.Uint32(l)))
			}
		case encTight:
			err = c.tight(w, hh)
		case encCursor:
			err = c.skip(int64(w*hh*c.bpp + (w+7)/8*hh))
		case encDesktop:
		case encExtSize:
			var l []byte
			if l, err = c.full(4); err == nil {
				err = c.skip(16 * int64(l[0]))
			}
		case encLastRect:
			return pixels, nil
		default:
			return pixels, fmt.Errorf("the VNC server sent encoding %d", enc)
		}
		if err != nil {
			return pixels, err
		}
		if enc >= 0 {
			pixels++
		}
	}
	return pixels, nil
}

// tight skips a Tight rectangle of w×h.
func (c *rfb) tight(w, h int) error {
	ctl, err := c.full(1)
	if err != nil {
		return err
	}
	switch kind := ctl[0] >> 4; {
	case kind == 0x8: // fill
		return c.skip(int64(c.tpixel))
	case kind == 0x9: // JPEG
		return c.compact()
	case kind > 0x9:
		return fmt.Errorf("a Tight rectangle of kind %#x", kind)
	default:
		size := w * h * c.tpixel
		if kind&0x4 != 0 {
			f, err := c.full(1)
			if err != nil {
				return err
			}
			switch f[0] {
			case 1: // palette
				n, err := c.full(1)
				if err != nil {
					return err
				}
				colours := int(n[0]) + 1
				if err := c.skip(int64(colours * c.tpixel)); err != nil {
					return err
				}
				if colours == 2 {
					size = (w + 7) / 8 * h
				} else {
					size = w * h
				}
			case 0, 2: // copy, gradient
			default:
				return fmt.Errorf("a Tight filter %d", f[0])
			}
		}
		if size < 12 {
			return c.skip(int64(size))
		}
		return c.compact()
	}
}

// compact skips data after its Tight compact length.
func (c *rfb) compact() error {
	n, shift := 0, 0
	for i := range 3 {
		b, err := c.full(1)
		if err != nil {
			return err
		}
		n |= int(b[0]&0x7f) << shift
		shift += 7
		if b[0]&0x80 == 0 || i == 2 {
			if i == 2 {
				n |= int(b[0]&0x80) << 14 // the third byte's eight bits
			}
			break
		}
	}
	return c.skip(int64(n))
}
