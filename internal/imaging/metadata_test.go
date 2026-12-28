package imaging

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"

	"github.com/songtianlun/diarum/internal/imaging/exiftest"
)

func pngWith(kind string, data []byte) []byte {
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
		out = append(append(append(out, kind...), data...), 0, 0, 0, 0)
	}
	chunk("IHDR", make([]byte, 13))
	chunk(kind, data)
	chunk("IEND", nil)
	return out
}

func webpWith(kind string, data []byte) []byte {
	out := []byte("RIFF\x00\x00\x00\x00WEBPVP8 \x03\x00\x00\x00abc\x00") // odd size, padded
	out = append(out, kind...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(data)))
	return append(out, data...)
}

func readBytes(t *testing.T, data []byte) Metadata {
	t.Helper()
	meta, err := ReadMetadata(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ReadMetadata: %v", err)
	}
	return meta
}

func TestReadMetadataFormats(t *testing.T) {
	tiff := exiftest.TIFF(binary.BigEndian, 31.2304, 121.4737, "2024:05:01 10:20:30")
	want := Metadata{HasLocation: true, Lat: 31.2304, Lng: 121.4737, Taken: "2024-05-01 10:20:30"}
	plain := exiftest.PlainJPEG()
	padded := append([]byte{0xFF, 0xD8, 0xFF, 0x01, 0xFF, 0xFF, 0xD0}, exiftest.WithEXIF(plain, tiff)[2:]...)
	xmpFirst := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, 5, 'x', 'm', 'p'}, exiftest.WithEXIF(plain, tiff)[2:]...)
	for name, data := range map[string][]byte{
		"jpeg":             exiftest.WithEXIF(plain, tiff),
		"jpeg fill bytes":  padded,
		"jpeg xmp first":   xmpFirst,
		"png":              pngWith("eXIf", tiff),
		"webp":             webpWith("EXIF", tiff),
		"webp with header": webpWith("EXIF", append([]byte("Exif\x00\x00"), tiff...)),
	} {
		if got := readBytes(t, data); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// The location and the time may sit in different blocks.
	split := exiftest.WithEXIF(exiftest.WithEXIF(plain, exiftest.TIFF(binary.LittleEndian, 0, 0, "2020:01:02 03:04:05")), exiftest.TIFF(binary.LittleEndian, 1, 2, ""))
	if got := readBytes(t, split); got != (Metadata{HasLocation: true, Lat: 1, Lng: 2, Taken: "2020-01-02 03:04:05"}) {
		t.Errorf("split blocks: %+v", got)
	}
}

func TestReadMetadataNothingToRead(t *testing.T) {
	photo := exiftest.JPEG(10, 20, "")
	for name, data := range map[string][]byte{
		"empty": nil, "text": []byte("definitely not a photo"),
		"plain jpeg": exiftest.PlainJPEG(), "short segment": {0xFF, 0xD8, 0xFF, 0xE1, 0, 1, 0, 0, 0, 0, 0, 0, 0},
		"garbage marker": append([]byte{0xFF, 0xD8, 0x00}, make([]byte, 12)...),
		"plain png":      pngWith("tEXt", []byte("a")), "png oversized": append(pngWith("tEXt", nil)[:33], 0xFF, 0xFF, 0xFF, 0xFF, 'e', 'X', 'I', 'f'),
		"plain webp": webpWith("ALPH", []byte("abcd")), "webp truncated chunk": webpWith("ICCP", nil)[:26],
		"bad byte order": pngWith("eXIf", []byte("XX\x00\x2a\x00\x00\x00\x08")), "tiny exif": pngWith("eXIf", []byte("MM")),
		"null island": exiftest.JPEG(0, 0, ""), "out of range": exiftest.JPEG(91, 20, ""),
	} {
		if got := readBytes(t, data); got != (Metadata{}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A file cut off anywhere never fails or panics.
	for i := range photo {
		readBytes(t, photo[:i])
	}
	for i := 0; i < 80; i++ {
		readBytes(t, pngWith("eXIf", exiftest.TIFF(binary.BigEndian, 1, 2, "2024:05:01 10:20:30"))[:i])
		readBytes(t, webpWith("EXIF", exiftest.TIFF(binary.BigEndian, 1, 2, ""))[:i])
	}
}

func TestReadMetadataSourceFailure(t *testing.T) {
	broken := errors.New("connection reset")
	photo := exiftest.JPEG(10, 20, "")
	r := io.MultiReader(bytes.NewReader(photo[:40]), iotest.ErrReader(broken))
	if _, err := ReadMetadata(r); !errors.Is(err, broken) {
		t.Fatalf("err = %v", err)
	}
	// What was read before the failure still counts.
	r = io.MultiReader(bytes.NewReader(photo[:len(photo)-20]), iotest.ErrReader(broken))
	if meta, err := ReadMetadata(iotest.OneByteReader(r)); err != nil || !meta.HasLocation {
		t.Fatalf("meta = %+v err = %v", meta, err)
	}
}

func TestDegrees(t *testing.T) {
	data := tiffData{order: binary.BigEndian, data: make([]byte, 24)}
	put := func(values ...uint32) {
		for i, v := range values {
			binary.BigEndian.PutUint32(data.data[i*4:], v)
		}
	}
	entry := tiffEntry{kind: typeRational, count: 3, raw: make([]byte, 4)}
	ref := func(s string) tiffEntry { return tiffEntry{kind: typeASCII, count: 2, raw: []byte(s + "\x00\x00\x00")} }

	put(30, 1, 303, 10, 0, 0) // 30° 30.3', seconds unused
	if got, ok := data.degrees(entry, ref("s"), "N", "S", 90); !ok || got != -30.505 {
		t.Fatalf("degrees = %v %v", got, ok)
	}
	if _, ok := data.degrees(entry, ref("?"), "N", "S", 90); ok {
		t.Fatal("unknown hemisphere accepted")
	}
	put(30, 0, 1, 1, 0, 1)
	if _, ok := data.degrees(entry, ref("N"), "N", "S", 90); ok {
		t.Fatal("zero denominator accepted")
	}
	entry.count = 4
	if _, ok := data.degrees(entry, ref("N"), "N", "S", 90); ok {
		t.Fatal("too many parts accepted")
	}
	if _, err := data.slice(20, 8); err == nil {
		t.Fatal("slice out of bounds accepted")
	}
	if data.text(tiffEntry{kind: typeASCII, count: 99, raw: []byte{0, 0, 0, 9}}) != "" {
		t.Fatal("text out of bounds accepted")
	}
}

func TestExifTime(t *testing.T) {
	for in, want := range map[string]string{
		"2024:02:29 08:00:01": "2024-02-29 08:00:01",
		"2023:02:29 08:00:01": "", "0000:00:00 00:00:00": "", "0001:01:01 00:00:00": "", "": "", "2024-01-01": "",
	} {
		if got := exifTime(in); got != want {
			t.Errorf("exifTime(%q) = %q", in, got)
		}
	}
}

func TestHasMetadata(t *testing.T) {
	for name, want := range map[string]bool{"a.JPG": true, "a.jpeg": true, "a.png": true, "a.webp": true, "a.gif": false, "a.mp4": false, "a": false} {
		if HasMetadata(name) != want {
			t.Errorf("HasMetadata(%q) = %v", name, !want)
		}
	}
}

func FuzzReadMetadata(f *testing.F) {
	tiff := exiftest.TIFF(binary.LittleEndian, 1, 2, "2024:05:01 10:20:30")
	f.Add(exiftest.WithEXIF(exiftest.PlainJPEG(), tiff))
	f.Add(pngWith("eXIf", tiff))
	f.Add(webpWith("EXIF", tiff))
	f.Fuzz(func(t *testing.T, data []byte) {
		meta, err := ReadMetadata(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if !(meta.Lat >= -90 && meta.Lat <= 90 && meta.Lng >= -180 && meta.Lng <= 180) {
			t.Fatalf("out of range: %+v", meta)
		}
	})
}
