package audio

import (
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
)

const (
	maxBoxes = 10000   // per container, against damaged files
	maxTable = 1 << 20 // bytes of one chapter track table or chpl box
)

// box is the payload of an MP4 atom.
type box struct {
	typ        string
	start, end int64
}

// boxes calls fn for each atom in [start, end) until it returns false.
func boxes(r io.ReaderAt, start, end int64, fn func(box) bool) {
	for n := 0; start+8 <= end && n < maxBoxes; n++ {
		h := readAt(r, start, 8)
		if h == nil {
			return
		}
		size, header := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch size {
		case 1:
			large := readAt(r, start+8, 8)
			if large == nil {
				return
			}
			size, header = int64(binary.BigEndian.Uint64(large)), 16
		case 0:
			size = end - start
		}
		if size < header || size > end-start {
			return
		}
		if !fn(box{string(h[4:]), start + header, start + size}) {
			return
		}
		start += size
	}
}

// find returns the first atom at the path below parent.
func find(r io.ReaderAt, parent box, path ...string) (box, bool) {
	for _, typ := range path {
		var found box
		ok := false
		boxes(r, parent.start, parent.end, func(b box) bool {
			if b.typ == typ {
				found, ok = b, true
			}
			return !ok
		})
		if !ok {
			return box{}, false
		}
		parent = found
	}
	return parent, true
}

// payload reads a whole atom of at most maxTable bytes.
func payload(r io.ReaderAt, b box) []byte {
	if n := b.end - b.start; n >= 0 && n <= maxTable {
		return readAt(r, b.start, int(n))
	}
	return nil
}

// timing reads the timescale and duration of an mvhd or mdhd atom.
func timing(r io.ReaderAt, b box) (scale uint32, duration uint64) {
	h := readAt(r, b.start, 4)
	if h == nil {
		return 0, 0
	}
	if h[0] == 1 {
		if d := readAt(r, b.start+20, 12); d != nil {
			return binary.BigEndian.Uint32(d), binary.BigEndian.Uint64(d[4:])
		}
	} else if d := readAt(r, b.start+12, 8); d != nil {
		return binary.BigEndian.Uint32(d), uint64(binary.BigEndian.Uint32(d[4:]))
	}
	return 0, 0
}

type mp4Track struct {
	id       uint32
	box      box
	chapters []uint32 // tref/chap: ids of the tracks holding chapter text
}

func probeMP4(r io.ReaderAt, size int64) Info {
	var info Info
	moov, ok := find(r, box{end: size}, "moov")
	if !ok {
		return info
	}
	if mvhd, ok := find(r, moov, "mvhd"); ok {
		if scale, d := timing(r, mvhd); scale > 0 {
			info.Duration = float64(d) / float64(scale)
		}
	}
	var tracks []mp4Track
	boxes(r, moov.start, moov.end, func(b box) bool {
		if b.typ != "trak" {
			return true
		}
		t := mp4Track{box: b}
		if tkhd, ok := find(r, b, "tkhd"); ok {
			if h := readAt(r, tkhd.start, 1); h != nil {
				off := int64(12)
				if h[0] == 1 {
					off = 20
				}
				if id := readAt(r, tkhd.start+off, 4); id != nil {
					t.id = binary.BigEndian.Uint32(id)
				}
			}
		}
		if chap, ok := find(r, b, "tref", "chap"); ok {
			ids := payload(r, chap)
			for ; len(ids) >= 4 && len(t.chapters) < 16; ids = ids[4:] {
				t.chapters = append(t.chapters, binary.BigEndian.Uint32(ids))
			}
		}
		tracks = append(tracks, t)
		return len(tracks) < 64
	})

	info.Chapters = textChapters(r, tracks)
	// Nero's list stops at 255 entries, so the longer of the two wins.
	if chpl, ok := find(r, moov, "udta", "chpl"); ok {
		if nero := neroChapters(payload(r, chpl)); len(nero) > len(info.Chapters) {
			info.Chapters = nero
		}
	}
	return info
}

// neroChapters parses chpl: version, flags, [4 reserved in version 1], count,
// then per chapter a start in 100 ns units and a length-prefixed title.
func neroChapters(b []byte) []Chapter {
	if len(b) < 5 {
		return nil
	}
	p := 4
	if b[0] != 0 {
		p += 4
	}
	if p >= len(b) {
		return nil
	}
	count := int(b[p])
	p++
	var out []Chapter
	for i := 0; i < count && p+9 <= len(b); i++ {
		start := binary.BigEndian.Uint64(b[p:])
		n := int(b[p+8])
		p += 9
		if p+n > len(b) {
			break
		}
		out = append(out, Chapter{Title: clean(string(b[p : p+n])), Start: float64(start) / 1e7})
		p += n
	}
	return out
}

// textChapters reads the QuickTime chapter tracks that other tracks refer to
// (one text sample per chapter) and returns the one with the most chapters,
// the first on a tie. Tracks are alternatives and are never combined.
func textChapters(r io.ReaderAt, tracks []mp4Track) []Chapter {
	var best []Chapter
	for _, t := range tracks {
		if !slices.ContainsFunc(tracks, func(ref mp4Track) bool { return slices.Contains(ref.chapters, t.id) }) {
			continue
		}
		// A video "chapter track" (thumbnails) has another handler.
		if hdlr, ok := find(r, t.box, "mdia", "hdlr"); ok {
			if h := readAt(r, hdlr.start+8, 4); h != nil && string(h) != "text" && string(h) != "sbtl" {
				continue
			}
		}
		if out := readTextTrack(r, t.box); len(out) > len(best) {
			best = out
		}
	}
	return best
}

func readTextTrack(r io.ReaderAt, trak box) []Chapter {
	mdia, ok := find(r, trak, "mdia")
	if !ok {
		return nil
	}
	mdhd, ok := find(r, mdia, "mdhd")
	if !ok {
		return nil
	}
	scale, _ := timing(r, mdhd)
	stbl, ok := find(r, mdia, "minf", "stbl")
	if scale == 0 || !ok {
		return nil
	}
	table := func(typ string) []byte {
		b, ok := find(r, stbl, typ)
		if !ok {
			return nil
		}
		return payload(r, b)
	}
	sizes := sampleSizes(table("stsz"))
	offsets := chunkOffsets(table("stco"), false)
	if offsets == nil {
		offsets = chunkOffsets(table("co64"), true)
	}
	stsc, stts := table("stsc"), table("stts")
	if len(sizes) == 0 || len(offsets) == 0 || len(stsc) < 8 || len(stts) < 8 {
		return nil
	}

	// Sample start times, from the run-length coded durations.
	starts := make([]float64, 0, len(sizes))
	var clock uint64
	for e := stts[8:]; len(e) >= 8 && len(starts) < len(sizes); e = e[8:] {
		count, delta := binary.BigEndian.Uint32(e), binary.BigEndian.Uint32(e[4:])
		for ; count > 0 && len(starts) < len(sizes); count-- {
			starts = append(starts, float64(clock)/float64(scale))
			clock += uint64(delta)
		}
	}

	// Walk the chunks; stsc says how many samples each run of chunks holds.
	out := make([]Chapter, 0, len(starts))
	runs := stsc[8:]
	perChunk, sample := uint32(0), 0
	for chunk, off := range offsets {
		for len(runs) >= 12 && binary.BigEndian.Uint32(runs) <= uint32(chunk+1) {
			perChunk = binary.BigEndian.Uint32(runs[4:])
			runs = runs[12:]
		}
		for i := uint32(0); i < perChunk && sample < len(starts); i++ {
			out = append(out, Chapter{Title: textSample(r, off, sizes[sample]), Start: starts[sample]})
			off += int64(sizes[sample])
			sample++
		}
		if sample >= len(starts) {
			break
		}
	}
	return out
}

// sampleSizes parses stsz: a common size or one per sample, capped at
// maxChapters samples.
func sampleSizes(b []byte) []uint32 {
	if len(b) < 12 {
		return nil
	}
	common, count := binary.BigEndian.Uint32(b[4:]), int(min(binary.BigEndian.Uint32(b[8:]), maxChapters))
	if common == 0 {
		count = min(count, (len(b)-12)/4)
	}
	out := make([]uint32, count)
	for i := range out {
		if out[i] = common; common == 0 {
			out[i] = binary.BigEndian.Uint32(b[12+4*i:])
		}
	}
	return out
}

func chunkOffsets(b []byte, wide bool) []int64 {
	if len(b) < 8 {
		return nil
	}
	width := 4
	if wide {
		width = 8
	}
	count := min(int(binary.BigEndian.Uint32(b[4:])), (len(b)-8)/width, maxChapters)
	out := make([]int64, count)
	for i := range out {
		if p := b[8+width*i:]; wide {
			out[i] = int64(binary.BigEndian.Uint64(p))
		} else {
			out[i] = int64(binary.BigEndian.Uint32(p))
		}
	}
	return out
}

// textSample reads a text sample: a 2-byte length, then UTF-8 or BOM-marked
// UTF-16. Trailing atoms (encd) are ignored.
func textSample(r io.ReaderAt, off int64, size uint32) string {
	b := readAt(r, off, int(min(size, 1024)))
	if len(b) < 2 {
		return ""
	}
	n := min(int(binary.BigEndian.Uint16(b)), len(b)-2)
	b = b[2 : 2+n]
	if len(b) >= 2 && (b[0] == 0xfe && b[1] == 0xff || b[0] == 0xff && b[1] == 0xfe) {
		return clean(decodeUTF16(b, binary.BigEndian))
	}
	return clean(string(b))
}

// decodeUTF16 decodes b, whose BOM overrides order.
func decodeUTF16(b []byte, order binary.ByteOrder) string {
	if len(b) >= 2 {
		switch {
		case b[0] == 0xfe && b[1] == 0xff:
			order, b = binary.BigEndian, b[2:]
		case b[0] == 0xff && b[1] == 0xfe:
			order, b = binary.LittleEndian, b[2:]
		}
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func clean(s string) string {
	s, _, _ = strings.Cut(s, "\x00")
	return strings.TrimSpace(strings.ToValidUTF8(s, ""))
}
