package speech

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// SampleRate is what the models listen at, and what the app records at.
const SampleRate = 16000

// ErrBadAudio is a recording that isn't PCM WAV.
var ErrBadAudio = errors.New("the recording isn't a PCM WAV file")

// Audio is mono samples in [-1, 1].
type Audio struct {
	Rate    int
	Samples []float32
}

// Seconds is how long it lasts.
func (a Audio) Seconds() float64 {
	if a.Rate == 0 {
		return 0
	}
	return float64(len(a.Samples)) / float64(a.Rate)
}

// DecodeWAV reads 16-bit or 32-bit float PCM WAV, mixing channels down.
func DecodeWAV(b []byte) (Audio, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return Audio{}, ErrBadAudio
	}
	var format, channels, bits uint16
	var rate uint32
	var data []byte
	for p := 12; p+8 <= len(b); {
		id := string(b[p : p+4])
		size := int(binary.LittleEndian.Uint32(b[p+4 : p+8]))
		body := b[p+8:]
		if size > len(body) {
			size = len(body) // a recorder that never wrote the final size
		}
		body = body[:size]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return Audio{}, ErrBadAudio
			}
			format = binary.LittleEndian.Uint16(body[0:2])
			channels = binary.LittleEndian.Uint16(body[2:4])
			rate = binary.LittleEndian.Uint32(body[4:8])
			bits = binary.LittleEndian.Uint16(body[14:16])
			if format == 0xFFFE && len(body) >= 26 { // WAVE_FORMAT_EXTENSIBLE: the subformat says
				format = binary.LittleEndian.Uint16(body[24:26])
			}
		case "data":
			data = body
		}
		p += 8 + size + size%2
	}
	if channels == 0 || rate == 0 || data == nil {
		return Audio{}, ErrBadAudio
	}
	width := int(bits / 8)
	frame := width * int(channels)
	if frame == 0 {
		return Audio{}, ErrBadAudio
	}
	n := len(data) / frame
	out := Audio{Rate: int(rate), Samples: make([]float32, n)}
	for i := range n {
		var sum float32
		for c := range int(channels) {
			o := i*frame + c*width
			switch {
			case format == 1 && bits == 16:
				sum += float32(int16(binary.LittleEndian.Uint16(data[o:]))) / 32768
			case format == 3 && bits == 32:
				sum += math.Float32frombits(binary.LittleEndian.Uint32(data[o:]))
			default:
				return Audio{}, fmt.Errorf("%w: format %d, %d bits", ErrBadAudio, format, bits)
			}
		}
		out.Samples[i] = sum / float32(channels)
	}
	return out, nil
}

// EncodeWAV writes 16-bit mono PCM WAV.
func EncodeWAV(a Audio) []byte {
	n := len(a.Samples)
	b := make([]byte, 44+2*n)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*n))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], uint32(a.Rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(a.Rate*2))
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*n))
	for i, s := range a.Samples {
		s = max(-1, min(1, s))
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(int16(math.Round(float64(s)*32767))))
	}
	return b
}

// Resample converts to rate by linear interpolation: enough for speech that
// a browser recorded at 44.1 or 48 kHz.
func Resample(a Audio, rate int) Audio {
	if a.Rate == rate || a.Rate == 0 || len(a.Samples) == 0 {
		return Audio{Rate: rate, Samples: a.Samples}
	}
	ratio := float64(a.Rate) / float64(rate)
	n := int(float64(len(a.Samples)) / ratio)
	out := make([]float32, n)
	for i := range n {
		pos := float64(i) * ratio
		j := int(pos)
		frac := float32(pos - float64(j))
		next := j + 1
		if next >= len(a.Samples) {
			next = len(a.Samples) - 1
		}
		out[i] = a.Samples[j]*(1-frac) + a.Samples[next]*frac
	}
	return Audio{Rate: rate, Samples: out}
}

// Silent is whether a recording never rises above a whisper: Whisper makes
// words up from silence ("Thank you."), so silence isn't sent to it.
func Silent(a Audio) bool {
	var peak float32
	for _, s := range a.Samples {
		peak = max(peak, s, -s)
	}
	return peak < 0.01
}
