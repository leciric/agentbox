package pool

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestTuneVNCRewritesQualityAndCompression(t *testing.T) {
	var in bytes.Buffer
	in.WriteString("RFB 003.008\n")
	in.Write([]byte{1, 1})
	in.Write(make([]byte, 20)) // SetPixelFormat
	list := []int32{encTight, encQuality0 + 8, encCompress0 + 2, encQuality0 + 1}
	h := []byte{2, 0, 0, byte(len(list))}
	in.Write(h)
	for _, e := range list {
		_ = binary.Write(&in, binary.BigEndian, e)
	}
	in.Write([]byte{5, 0, 0, 1, 0, 2}) // PointerEvent
	in.Write([]byte{99, 1, 2, 3})      // unknown: passes through
	var out bytes.Buffer
	_ = TuneVNC(&out, bytes.NewReader(in.Bytes()), VNCEncodings{Quality: 5, Compress: 6})
	if out.Len() != in.Len() {
		t.Fatalf("wrote %d bytes of %d", out.Len(), in.Len())
	}
	b := out.Bytes()[12+2+20+4:]
	want := []int32{encTight, encQuality0 + 5, encCompress0 + 6, encQuality0 + 1}
	for i, w := range want {
		if got := int32(binary.BigEndian.Uint32(b[4*i:])); got != w {
			t.Errorf("encoding %d: %d, want %d", i, got, w)
		}
	}
	if !bytes.HasSuffix(out.Bytes(), []byte{5, 0, 0, 1, 0, 2, 99, 1, 2, 3}) {
		t.Error("what followed changed")
	}
}
