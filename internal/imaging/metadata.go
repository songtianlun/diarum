package imaging

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"path/filepath"
	"strings"
	"time"
)

// Metadata is what Diarum reads from a photo's EXIF block: where and when it
// was taken. Either part may be missing.
type Metadata struct {
	// HasLocation tells whether Lat and Lng (WGS84 degrees) are set.
	HasLocation bool
	Lat, Lng    float64
	// Taken is the camera's local time, "2006-01-02 15:04:05"; "" if unknown.
	Taken string
}

// maxExifBytes bounds an EXIF block. JPEG caps it at 64KB by design; the
// other formats do not, so a forged size must not make us allocate it.
const maxExifBytes = 1 << 20

var exifHeader = []byte("Exif\x00\x00")

// HasMetadata reports whether photos with this file name can carry EXIF.
func HasMetadata(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

// ReadMetadata reads a photo's EXIF metadata. It streams, stopping as soon as
// it can (for a JPEG, before the pixels), so remote originals are not
// downloaded whole. A file without EXIF, damaged or in another format gives
// empty metadata; an error only means that r itself failed, so the caller
// can try again later.
func ReadMetadata(r io.Reader) (Metadata, error) {
	source := &errorKeeper{r: r}
	br := bufio.NewReaderSize(source, 16<<10)
	var meta Metadata
	head, _ := br.Peek(12)
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8}):
		meta = readJPEGMetadata(br)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		meta = readPNGMetadata(br)
	case len(head) == 12 && string(head[:4]) == "RIFF" && string(head[8:]) == "WEBP":
		meta = readWebPMetadata(br)
	}
	if source.err != nil && !meta.HasLocation {
		return Metadata{}, source.err
	}
	return meta, nil
}

// errorKeeper remembers a read failure, which the format readers (that stop
// at any error) would otherwise mistake for a damaged file.
type errorKeeper struct {
	r   io.Reader
	err error
}

func (k *errorKeeper) Read(p []byte) (int, error) {
	n, err := k.r.Read(p)
	if err != nil && err != io.EOF {
		k.err = err
	}
	return n, err
}

// add fills in what other knows and m does not: a file can hold several EXIF
// blocks.
func (m *Metadata) add(other Metadata) {
	if !m.HasLocation && other.HasLocation {
		m.HasLocation, m.Lat, m.Lng = true, other.Lat, other.Lng
	}
	if m.Taken == "" {
		m.Taken = other.Taken
	}
}

func skip(r *bufio.Reader, n int64) bool {
	_, err := io.CopyN(io.Discard, r, n)
	return err == nil
}

func readJPEGMetadata(r *bufio.Reader) Metadata {
	var meta Metadata
	if !skip(r, 2) {
		return meta
	}
	for {
		if b, err := r.ReadByte(); err != nil || b != 0xFF {
			return meta
		}
		marker := byte(0xFF)
		for marker == 0xFF { // any number of fill bytes may precede a marker
			var err error
			if marker, err = r.ReadByte(); err != nil {
				return meta
			}
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) { // no payload
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // the pixels start: no EXIF after
			return meta
		}
		var size [2]byte
		if _, err := io.ReadFull(r, size[:]); err != nil {
			return meta
		}
		length := int64(binary.BigEndian.Uint16(size[:])) - 2
		if length < 0 {
			return meta
		}
		if marker != 0xE1 {
			if !skip(r, length) {
				return meta
			}
			continue
		}
		segment := make([]byte, length)
		if _, err := io.ReadFull(r, segment); err != nil {
			return meta
		}
		if tiff, ok := bytes.CutPrefix(segment, exifHeader); ok {
			meta.add(parseExif(tiff))
			if meta.HasLocation && meta.Taken != "" {
				return meta
			}
		}
	}
}

func readPNGMetadata(r *bufio.Reader) Metadata {
	if !skip(r, 8) {
		return Metadata{}
	}
	for {
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return Metadata{}
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		switch string(header[4:]) {
		case "eXIf":
			return readExifChunk(r, length)
		case "IEND":
			return Metadata{}
		}
		if !skip(r, length+4) { // the CRC follows the data
			return Metadata{}
		}
	}
}

func readWebPMetadata(r *bufio.Reader) Metadata {
	if !skip(r, 12) {
		return Metadata{}
	}
	for {
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return Metadata{}
		}
		length := int64(binary.LittleEndian.Uint32(header[4:]))
		if string(header[:4]) == "EXIF" {
			return readExifChunk(r, length)
		}
		if !skip(r, length+length%2) { // chunks are padded to even sizes
			return Metadata{}
		}
	}
}

func readExifChunk(r *bufio.Reader, length int64) Metadata {
	if length > maxExifBytes {
		return Metadata{}
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return Metadata{}
	}
	// Some writers keep the JPEG header in front of the TIFF data.
	return parseExif(bytes.TrimPrefix(data, exifHeader))
}

// EXIF tags read by parseExif, and the TIFF types they use.
const (
	tagExifIFD          = 0x8769
	tagGPSIFD           = 0x8825
	tagDateTimeOriginal = 0x9003
	tagGPSLatitudeRef   = 1
	tagGPSLatitude      = 2
	tagGPSLongitudeRef  = 3
	tagGPSLongitude     = 4

	typeASCII    = 2
	typeLong     = 4
	typeRational = 5
	typeIFD      = 13
)

var errBadTIFF = errors.New("invalid TIFF data")

// tiffData is an EXIF block. Its offsets come from the file and are never
// trusted: every access goes through slice.
type tiffData struct {
	data  []byte
	order binary.ByteOrder
}

type tiffEntry struct {
	kind  uint16
	count uint32
	raw   []byte // the entry's 4 byte value field
}

func (t tiffData) slice(offset, length int64) ([]byte, error) {
	if offset < 0 || length < 0 || offset+length > int64(len(t.data)) {
		return nil, errBadTIFF
	}
	return t.data[offset : offset+length], nil
}

// directory reads the tags of the IFD at offset; whatever is readable when
// the directory is cut short.
func (t tiffData) directory(offset uint32) map[uint16]tiffEntry {
	entries := map[uint16]tiffEntry{}
	head, err := t.slice(int64(offset), 2)
	if err != nil {
		return entries
	}
	for i := int64(0); i < int64(t.order.Uint16(head)); i++ {
		raw, err := t.slice(int64(offset)+2+i*12, 12)
		if err != nil {
			break
		}
		entries[t.order.Uint16(raw)] = tiffEntry{kind: t.order.Uint16(raw[2:]), count: t.order.Uint32(raw[4:]), raw: raw[8:12]}
	}
	return entries
}

// value returns an entry's bytes, stored inline when they fit in 4.
func (t tiffData) value(entry tiffEntry, unit int64) ([]byte, error) {
	size := int64(entry.count) * unit
	if size <= 4 {
		return entry.raw[:size], nil
	}
	return t.slice(int64(t.order.Uint32(entry.raw)), size)
}

func (t tiffData) text(entry tiffEntry) string {
	if entry.kind != typeASCII {
		return ""
	}
	value, err := t.value(entry, 1)
	if err != nil {
		return ""
	}
	text, _, _ := strings.Cut(string(value), "\x00")
	return strings.TrimSpace(text)
}

func (t tiffData) pointer(entry tiffEntry) (uint32, bool) {
	if (entry.kind != typeLong && entry.kind != typeIFD) || entry.count != 1 {
		return 0, false
	}
	return t.order.Uint32(entry.raw), true
}

// degrees reads a GPS coordinate: degrees, minutes and seconds as rationals,
// negative for the southern or western half (ref "S" or "W").
func (t tiffData) degrees(entry, refEntry tiffEntry, positive, negative string, limit float64) (float64, bool) {
	if entry.kind != typeRational || entry.count == 0 || entry.count > 3 {
		return 0, false
	}
	raw, err := t.value(entry, 8)
	if err != nil {
		return 0, false
	}
	var total float64
	scale := 1.0
	for i := 0; i < int(entry.count); i++ {
		numerator := t.order.Uint32(raw[i*8:])
		denominator := t.order.Uint32(raw[i*8+4:])
		if denominator == 0 {
			// Unused minutes or seconds are sometimes written as 0/0.
			if i == 0 || numerator != 0 {
				return 0, false
			}
		} else {
			total += float64(numerator) / float64(denominator) / scale
		}
		scale *= 60
	}
	if total > limit {
		return 0, false
	}
	switch strings.ToUpper(t.text(refEntry)) {
	case positive:
	case negative:
		total = -total
	default:
		// Without a hemisphere the position is a guess between two places.
		return 0, false
	}
	return math.Round(total*1e6) / 1e6, true
}

func parseExif(data []byte) Metadata {
	var meta Metadata
	if len(data) < 8 {
		return meta
	}
	t := tiffData{data: data}
	switch string(data[:2]) {
	case "II":
		t.order = binary.LittleEndian
	case "MM":
		t.order = binary.BigEndian
	default:
		return meta
	}
	root := t.directory(t.order.Uint32(data[4:]))
	if offset, ok := t.pointer(root[tagExifIFD]); ok {
		meta.Taken = exifTime(t.text(t.directory(offset)[tagDateTimeOriginal]))
	}
	if offset, ok := t.pointer(root[tagGPSIFD]); ok {
		gps := t.directory(offset)
		lat, okLat := t.degrees(gps[tagGPSLatitude], gps[tagGPSLatitudeRef], "N", "S", 90)
		lng, okLng := t.degrees(gps[tagGPSLongitude], gps[tagGPSLongitudeRef], "E", "W", 180)
		// Cameras without a fix write 0,0, a spot in the open Atlantic.
		if okLat && okLng && (lat != 0 || lng != 0) {
			meta.HasLocation, meta.Lat, meta.Lng = true, lat, lng
		}
	}
	return meta
}

// exifTime turns "2006:01:02 15:04:05" into a sortable date and time; "" for
// an unset or impossible one (cameras write zeros or blanks for those).
func exifTime(value string) string {
	taken, err := time.Parse("2006:01:02 15:04:05", value)
	if err != nil || taken.Year() < 1900 {
		return ""
	}
	return taken.Format("2006-01-02 15:04:05")
}
