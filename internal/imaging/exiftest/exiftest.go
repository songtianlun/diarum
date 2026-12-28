// Package exiftest builds photos with known EXIF metadata for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"math"
)

type entry struct {
	tag, kind uint16
	count     uint32
	data      []byte
}

// TIFF returns an EXIF block with a GPS position and, when taken
// ("2006:01:02 15:04:05") is not empty, the time the photo was taken.
func TIFF(order binary.ByteOrder, lat, lng float64, taken string) []byte {
	mark := "MM"
	if order == binary.ByteOrder(binary.LittleEndian) {
		mark = "II"
	}
	out := append([]byte(mark), 0, 0, 0, 0, 0, 0)
	order.PutUint16(out[2:], 42)
	order.PutUint32(out[4:], 8)

	hemisphere := func(value float64, positive, negative string) []byte {
		if value < 0 {
			return []byte(negative + "\x00")
		}
		return []byte(positive + "\x00")
	}
	degrees := func(value float64) []byte {
		value = math.Abs(value)
		whole := math.Floor(value)
		minutes := math.Floor((value - whole) * 60)
		seconds := (value - whole - minutes/60) * 3600
		raw := make([]byte, 24)
		for i, part := range [][2]uint32{{uint32(whole), 1}, {uint32(minutes), 1}, {uint32(math.Round(seconds * 10000)), 10000}} {
			order.PutUint32(raw[i*8:], part[0])
			order.PutUint32(raw[i*8+4:], part[1])
		}
		return raw
	}
	gps := []entry{
		{1, 2, 2, hemisphere(lat, "N", "S")},
		{2, 5, 3, degrees(lat)},
		{3, 2, 2, hemisphere(lng, "E", "W")},
		{4, 5, 3, degrees(lng)},
	}

	// directory appends an IFD followed by the values that do not fit in it.
	directory := func(entries []entry) {
		start := len(out)
		values := start + 2 + len(entries)*12 + 4
		out = append(out, make([]byte, values-start)...)
		order.PutUint16(out[start:], uint16(len(entries)))
		for i, e := range entries {
			field := start + 2 + i*12
			order.PutUint16(out[field:], e.tag)
			order.PutUint16(out[field+2:], e.kind)
			order.PutUint32(out[field+4:], e.count)
			if len(e.data) <= 4 {
				copy(out[field+8:], e.data)
				continue
			}
			order.PutUint32(out[field+8:], uint32(len(out)))
			out = append(out, e.data...)
		}
	}
	pointer := func(offset int) []byte {
		raw := make([]byte, 4)
		order.PutUint32(raw, uint32(offset))
		return raw
	}

	if taken == "" {
		directory([]entry{{0x8825, 4, 1, pointer(8 + 2 + 12 + 4)}})
	} else {
		exifAt := 8 + 2 + 2*12 + 4
		text := append([]byte(taken), 0)
		gpsAt := exifAt + 2 + 12 + 4 + len(text)
		directory([]entry{{0x8769, 4, 1, pointer(exifAt)}, {0x8825, 4, 1, pointer(gpsAt)}})
		directory([]entry{{0x9003, 2, uint32(len(text)), text}})
	}
	directory(gps)
	return out
}

// WithEXIF inserts an EXIF block into a JPEG.
func WithEXIF(photo, tiff []byte) []byte {
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	return bytes.Join([][]byte{photo[:2], segment, payload, photo[2:]}, nil)
}

// PlainJPEG returns a small photo without EXIF.
func PlainJPEG() []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)
	return buf.Bytes()
}

// JPEG returns a small photo taken at the given place and time.
func JPEG(lat, lng float64, taken string) []byte {
	return WithEXIF(PlainJPEG(), TIFF(binary.LittleEndian, lat, lng, taken))
}
