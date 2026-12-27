package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func be32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func atom(typ string, parts ...[]byte) []byte {
	body := slices.Concat(parts...)
	return slices.Concat(be32(uint32(8+len(body))), []byte(typ), body)
}

func full(typ string, parts ...[]byte) []byte {
	return atom(typ, append([][]byte{be32(0)}, parts...)...)
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func check(t *testing.T, path string, duration float64, want []Chapter) {
	t.Helper()
	info, err := Probe(path)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(info.Duration-duration) > 0.01 {
		t.Errorf("duration = %v, want %v", info.Duration, duration)
	}
	if !slices.Equal(info.Chapters, want) {
		t.Errorf("chapters = %+v, want %+v", info.Chapters, want)
	}
}

func TestNeroChapters(t *testing.T) {
	chpl := func(at uint64, title string) []byte {
		return slices.Concat(binary.BigEndian.AppendUint64(nil, at), []byte{byte(len(title))}, []byte(title))
	}
	data := slices.Concat(
		atom("ftyp", []byte("M4B ")),
		// The audio comes before moov, as many encoders write it.
		atom("mdat", make([]byte, 100)),
		atom("moov",
			full("mvhd", be32(0, 0, 1000, 90_000)),
			atom("udta", atom("chpl", []byte{1, 0, 0, 0}, be32(0), []byte{2}, chpl(0, "Intro"), chpl(30*1e7, "Two"))),
		),
	)
	check(t, write(t, "a.m4b", data), 90, []Chapter{{"Intro", 0, 30}, {"Two", 30, 90}})
}

func TestQuickTimeChapterTrack(t *testing.T) {
	sample := func(title []byte) []byte {
		return slices.Concat(binary.BigEndian.AppendUint16(nil, uint16(len(title))), title)
	}
	one := sample([]byte("One"))
	two := sample([]byte{0xfe, 0xff, 0, 'T', 0, 'w', 0, 'o'}) // UTF-16
	ftyp := atom("ftyp", []byte("M4B "))
	mdat := atom("mdat", one, two)
	first := uint32(len(ftyp) + 8)
	moov := atom("moov",
		full("mvhd", be32(0, 0, 600, 60*600)),
		atom("trak",
			full("tkhd", be32(0, 0, 1)),
			atom("tref", atom("chap", be32(2))),
		),
		atom("trak",
			full("tkhd", be32(0, 0, 2)),
			atom("mdia",
				full("mdhd", be32(0, 0, 1000, 60_000)),
				full("hdlr", be32(0), []byte("text")),
				atom("minf", atom("stbl",
					full("stts", be32(2, 1, 25_000, 1, 35_000)),
					full("stsz", be32(0, 2, uint32(len(one)), uint32(len(two)))),
					full("stsc", be32(1, 1, 1, 1)),
					full("stco", be32(2, first, first+uint32(len(one)))),
				)),
			),
		),
	)
	check(t, write(t, "b.m4b", slices.Concat(ftyp, mdat, moov)), 60, []Chapter{{"One", 0, 25}, {"Two", 25, 60}})
}

func id3Frame(id string, body []byte) []byte {
	return slices.Concat([]byte(id), be32(uint32(len(body))), []byte{0, 0}, body)
}

// mp3 is an ID3v2.3 tag followed by n frames of 128 kbit/s, 44.1 kHz stereo.
func mp3(frames []byte, n int, xingFrames uint32) []byte {
	const length = 417
	audio := make([]byte, n*length)
	for i := range n {
		copy(audio[i*length:], []byte{0xff, 0xfb, 0x90, 0x00})
	}
	if xingFrames > 0 {
		copy(audio[36:], slices.Concat([]byte("Xing"), be32(1, xingFrames)))
	}
	size := len(frames)
	header := []byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21 & 0x7f), byte(size >> 14 & 0x7f), byte(size >> 7 & 0x7f), byte(size & 0x7f)}
	return slices.Concat(header, frames, audio)
}

func TestID3Chapters(t *testing.T) {
	chap := func(id string, start, end uint32, title []byte) []byte {
		return id3Frame("CHAP", slices.Concat([]byte(id+"\x00"), be32(start, end, math.MaxUint32, math.MaxUint32), id3Frame("TIT2", title)))
	}
	utf16 := []byte{1, 0xff, 0xfe, 'B', 0, 0xfc, 0}
	tag := slices.Concat(
		id3Frame("APIC", bytes.Repeat([]byte{1}, 3000)),
		// Written out of order, and the hidden chapter is not in the CTOC.
		chap("c2", 4000, 9000, utf16),
		chap("c1", 0, 4000, []byte("\x00Caf\xe9")),
		chap("hidden", 2000, 3000, []byte("\x03no")),
		id3Frame("CTOC", []byte("toc\x00\x03\x02c1\x00c2\x00")),
	)
	// The Xing header gives 1000 frames of 1152 samples.
	check(t, write(t, "c.mp3", mp3(tag, 3, 1000)), 1000*1152/44100.0,
		[]Chapter{{"Café", 0, 4}, {"Bü", 4, 1000 * 1152 / 44100.0}})
}

func TestMP3ConstantBitrate(t *testing.T) {
	data := mp3(nil, 100, 0)
	check(t, write(t, "d.mp3", data), 100*417*8/128000.0, nil)
}

func TestDamagedFilesAreNotErrors(t *testing.T) {
	for name, data := range map[string][]byte{
		"a.m4b":  atom("moov", be32(0xffffffff), []byte("trak")),
		"b.mp3":  {'I', 'D', '3', 4, 0, 0x40, 0x7f, 0x7f, 0x7f, 0x7f, 'C', 'H', 'A', 'P'},
		"c.flac": []byte("fLaC"),
		"d.ogg":  nil,
	} {
		info, err := Probe(write(t, name, data))
		if err != nil || info.Duration != 0 || len(info.Chapters) != 0 {
			t.Errorf("%s: %+v %v", name, info, err)
		}
	}
}

func TestTidyShortChapters(t *testing.T) {
	for _, c := range []struct {
		name     string
		duration float64
		in, want []Chapter
	}{
		{"spillover", 10, []Chapter{{"a", 0, 0}, {"b", 0.5, 0}, {"c", 5, 0}, {"d", 9.5, 0}},
			[]Chapter{{"b", 0.5, 5}, {"c", 5, 10}}},
		{"all short keeps the longest", 1.2, []Chapter{{"a", 0, 0}, {"b", 0.3, 0}},
			[]Chapter{{"b", 0.3, 1.2}}},
		{"unknown duration keeps the last", 0, []Chapter{{"a", 0, 0}, {"b", 0, 0}},
			[]Chapter{{"b", 0, 0}}},
	} {
		if got := tidy(c.in, c.duration); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
