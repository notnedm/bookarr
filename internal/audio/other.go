package audio

import (
	"bytes"
	"encoding/binary"
	"io"
)

// skipID3 is the offset of the data after a leading ID3v2 tag.
func skipID3(r io.ReaderAt) int64 {
	if h := readAt(r, 0, 10); h != nil && string(h[:3]) == "ID3" {
		return 10 + syncsafe(h[6:10])
	}
	return 0
}

// probeFLAC reads STREAMINFO, always the first metadata block.
func probeFLAC(r io.ReaderAt, _ int64) Info {
	b := readAt(r, skipID3(r), 4+4+18)
	if b == nil || string(b[:4]) != "fLaC" || b[4]&0x7f != 0 {
		return Info{}
	}
	s := b[8:]
	rate := int(s[10])<<12 | int(s[11])<<4 | int(s[12])>>4
	total := uint64(s[13]&0x0f)<<32 | uint64(binary.BigEndian.Uint32(s[14:]))
	if rate == 0 {
		return Info{}
	}
	return Info{Duration: float64(total) / float64(rate)}
}

// probeOgg divides the last page's granule position by the sample rate of a
// Vorbis or Opus stream.
func probeOgg(r io.ReaderAt, size int64) Info {
	head := make([]byte, min(size, 512))
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	var rate, skip float64
	if i := bytes.Index(head, []byte("\x01vorbis")); i >= 0 && i+16 <= len(head) {
		rate = float64(binary.LittleEndian.Uint32(head[i+12:]))
	} else if i := bytes.Index(head, []byte("OpusHead")); i >= 0 && i+12 <= len(head) {
		rate, skip = 48000, float64(binary.LittleEndian.Uint16(head[i+10:]))
	}
	if rate == 0 {
		return Info{}
	}
	tail := make([]byte, min(size, 64<<10))
	n, _ = r.ReadAt(tail, size-int64(len(tail)))
	tail = tail[:n]
	i := bytes.LastIndex(tail, []byte("OggS"))
	if i < 0 || i+14 > len(tail) {
		return Info{}
	}
	granule := float64(binary.LittleEndian.Uint64(tail[i+6:]))
	return Info{Duration: max(0, granule-skip) / rate}
}

var aacRates = [13]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// probeAAC estimates an ADTS stream's length from its first frames.
func probeAAC(r io.ReaderAt, size int64) Info {
	start := skipID3(r)
	buf := make([]byte, max(0, min(size-start, 128<<10)))
	n, _ := r.ReadAt(buf, start)
	buf = buf[:n]
	frames, used, rate := 0, 0, 0
	for used+7 <= len(buf) {
		h := buf[used:]
		if h[0] != 0xff || h[1]&0xf6 != 0xf0 {
			break
		}
		sr := int(h[2] >> 2 & 0x0f)
		length := int(h[3]&3)<<11 | int(h[4])<<3 | int(h[5])>>5
		if sr >= len(aacRates) || length < 7 {
			break
		}
		rate = aacRates[sr]
		used += length
		frames++
	}
	if frames == 0 {
		return Info{}
	}
	seconds := float64(frames) * 1024 / float64(rate)
	return Info{Duration: seconds * float64(size-start) / float64(used)}
}
