package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
)

const (
	maxFrame  = 64 << 10 // bytes of one CHAP or CTOC frame
	maxUnsync = 8 << 20  // an ID3v2.3 tag that has to be decoded as a whole
	syncScan  = 64 << 10 // how far past the tag the first MPEG frame may start
)

func probeMP3(r io.ReaderAt, size int64) Info {
	var info Info
	audioStart := int64(0)
	if h := readAt(r, 0, 10); h != nil && string(h[:3]) == "ID3" {
		tagSize := syncsafe(h[6:10])
		audioStart = 10 + tagSize
		if h[5]&0x10 != 0 { // footer
			audioStart += 10
		}
		info.Chapters = id3Chapters(r, h[3], h[5], min(10+tagSize, size))
	}
	info.Duration = mp3Duration(r, size, audioStart)
	return info
}

func syncsafe(b []byte) int64 {
	return int64(b[0]&0x7f)<<21 | int64(b[1]&0x7f)<<14 | int64(b[2]&0x7f)<<7 | int64(b[3]&0x7f)
}

// deunsync reverses ID3 unsynchronisation: FF 00 stands for FF.
func deunsync(b []byte) []byte { return bytes.ReplaceAll(b, []byte{0xff, 0x00}, []byte{0xff}) }

type id3Toc struct {
	top      bool
	children []string
}

type id3Chap struct {
	id string
	Chapter
}

// id3Chapters reads the CHAP and CTOC frames of an ID3v2.3 or 2.4 tag ending at
// end. Other frames, such as cover art, are skipped without being read.
func id3Chapters(r io.ReaderAt, version, flags byte, end int64) []Chapter {
	if version != 3 && version != 4 {
		return nil
	}
	pos := int64(10)
	if version == 3 && flags&0x80 != 0 {
		if end-pos > maxUnsync {
			return nil
		}
		b := readAt(r, pos, int(end-pos))
		if b == nil {
			return nil
		}
		b = deunsync(b)
		r, pos, end = bytes.NewReader(b), 0, int64(len(b))
	}
	if flags&0x40 != 0 { // extended header
		h := readAt(r, pos, 4)
		if h == nil {
			return nil
		}
		if version == 3 {
			pos += 4 + int64(binary.BigEndian.Uint32(h))
		} else {
			pos += syncsafe(h)
		}
	}

	var chaps []id3Chap
	tocs := map[string]id3Toc{}
	for pos+10 <= end && len(chaps) < maxChapters {
		h := readAt(r, pos, 10)
		if h == nil || h[0] == 0 { // padding
			break
		}
		n := int64(binary.BigEndian.Uint32(h[4:]))
		if version == 4 {
			n = syncsafe(h[4:])
		}
		pos += 10
		if n > end-pos {
			break
		}
		id, format := string(h[:4]), h[9]
		start := pos
		pos += n
		if (id != "CHAP" && id != "CTOC") || n > maxFrame {
			continue
		}
		// Compressed and encrypted frames are not worth supporting.
		if version == 3 && format&0xc0 != 0 || version == 4 && format&0x0c != 0 {
			continue
		}
		b := readAt(r, start, int(n))
		if b == nil {
			break
		}
		if version == 4 {
			if format&0x01 != 0 && len(b) >= 4 { // data length indicator
				b = b[4:]
			}
			if format&0x02 != 0 {
				b = deunsync(b)
			}
		}
		element, rest, ok := bytes.Cut(b, []byte{0})
		if !ok {
			continue
		}
		switch id {
		case "CHAP":
			if len(rest) < 16 {
				continue
			}
			startMS, endMS := binary.BigEndian.Uint32(rest), binary.BigEndian.Uint32(rest[4:])
			chaps = append(chaps, id3Chap{string(element), Chapter{
				Title: id3Title(rest[16:], version),
				Start: float64(startMS) / 1000,
				End:   float64(endMS) / 1000,
			}})
		case "CTOC":
			if len(rest) < 2 {
				continue
			}
			toc := id3Toc{top: rest[0]&0x02 != 0}
			count, rest := int(rest[1]), rest[2:]
			for range count {
				child, tail, ok := bytes.Cut(rest, []byte{0})
				if !ok {
					break
				}
				toc.children = append(toc.children, string(child))
				rest = tail
			}
			tocs[string(element)] = toc
		}
	}

	listed := tocMembers(tocs)
	out := make([]Chapter, 0, len(chaps))
	for _, c := range chaps {
		if listed == nil || listed[c.id] {
			out = append(out, c.Chapter)
		}
	}
	// A table of contents naming none of the chapters is broken; keep them all.
	if len(out) == 0 {
		for _, c := range chaps {
			out = append(out, c.Chapter)
		}
	}
	return out
}

// tocMembers lists the elements reachable from the top-level CTOC, or nil when
// there is none.
func tocMembers(tocs map[string]id3Toc) map[string]bool {
	var queue []string
	for id, t := range tocs {
		if t.top {
			queue = append(queue, id)
		}
	}
	if queue == nil {
		return nil
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, child := range tocs[id].children {
			if !seen[child] {
				seen[child] = true
				queue = append(queue, child)
			}
		}
	}
	return seen
}

// id3Title finds the TIT2 subframe of a CHAP frame.
func id3Title(b []byte, version byte) string {
	for len(b) >= 10 {
		n := int64(binary.BigEndian.Uint32(b[4:]))
		if version == 4 {
			n = syncsafe(b[4:])
		}
		if n > int64(len(b)-10) {
			break
		}
		if string(b[:4]) == "TIT2" && n > 1 {
			return id3Text(b[10], b[11:10+n])
		}
		b = b[10+n:]
	}
	return ""
}

func id3Text(encoding byte, b []byte) string {
	switch encoding {
	case 0: // ISO 8859-1
		runes := make([]rune, len(b))
		for i, c := range b {
			runes[i] = rune(c)
		}
		return clean(string(runes))
	case 1:
		return clean(decodeUTF16(b, binary.LittleEndian))
	case 2:
		return clean(decodeUTF16(b, binary.BigEndian))
	}
	return clean(string(b))
}

type mpegFrame struct {
	bitrate    int // bit/s
	sampleRate int
	samples    int // per frame
	length     int // bytes
	sideInfo   int
}

var (
	mpegBitrates = [2][3][15]int{
		{ // MPEG 1, layers I, II, III
			{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
			{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
		},
		{ // MPEG 2 and 2.5
			{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
			{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		},
	}
	mpegRates = [3]int{44100, 48000, 32000}
)

func parseFrame(h []byte) (mpegFrame, bool) {
	var f mpegFrame
	if len(h) < 4 || h[0] != 0xff || h[1]&0xe0 != 0xe0 {
		return f, false
	}
	version := h[1] >> 3 & 3 // 0: 2.5, 2: 2, 3: 1
	layer := 4 - int(h[1]>>1&3)
	br, sr := int(h[2]>>4), int(h[2]>>2&3)
	if version == 1 || layer == 4 || br == 0 || br == 15 || sr == 3 {
		return f, false
	}
	table, shift := 0, 0
	switch version {
	case 2:
		table, shift = 1, 1
	case 0:
		table, shift = 1, 2
	}
	f.bitrate = mpegBitrates[table][layer-1][br] * 1000
	f.sampleRate = mpegRates[sr] >> shift
	padding := int(h[2] >> 1 & 1)
	mono := h[3]>>6 == 3
	switch {
	case layer == 1:
		f.samples = 384
		f.length = (12*f.bitrate/f.sampleRate + padding) * 4
	case layer == 3 && table == 1:
		f.samples = 576
		f.length = 72*f.bitrate/f.sampleRate + padding
	default:
		f.samples = 1152
		f.length = 144*f.bitrate/f.sampleRate + padding
	}
	switch {
	case table == 0 && !mono:
		f.sideInfo = 32
	case table == 1 && mono:
		f.sideInfo = 9
	default:
		f.sideInfo = 17
	}
	return f, true
}

// mp3Duration uses the frame count of a Xing or VBRI header and otherwise
// assumes a constant bitrate.
func mp3Duration(r io.ReaderAt, size, start int64) float64 {
	if start >= size {
		return 0
	}
	buf := make([]byte, min(size-start, syncScan))
	n, _ := r.ReadAt(buf, start)
	buf = buf[:n]
	for i := 0; i+4 <= len(buf); i++ {
		f, ok := parseFrame(buf[i:])
		if !ok {
			continue
		}
		// A lone sync pattern in junk is not a frame: the next one must follow.
		if next := i + f.length; next+4 <= len(buf) {
			if _, ok := parseFrame(buf[next:]); !ok {
				continue
			}
		}
		frame := buf[i:]
		if x := 4 + f.sideInfo; len(frame) >= x+12 {
			tag := string(frame[x : x+4])
			if (tag == "Xing" || tag == "Info") && frame[x+7]&1 != 0 {
				return float64(binary.BigEndian.Uint32(frame[x+8:])) * float64(f.samples) / float64(f.sampleRate)
			}
		}
		if len(frame) >= 36+18 && string(frame[36:40]) == "VBRI" {
			return float64(binary.BigEndian.Uint32(frame[50:])) * float64(f.samples) / float64(f.sampleRate)
		}
		length := size - start - int64(i)
		if tail := readAt(r, size-128, 3); slices.Equal(tail, []byte("TAG")) {
			length -= 128
		}
		return float64(length) * 8 / float64(f.bitrate)
	}
	return 0
}
