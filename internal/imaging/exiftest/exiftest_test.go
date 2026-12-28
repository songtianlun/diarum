package exiftest_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/songtianlun/diarum/internal/imaging"
	"github.com/songtianlun/diarum/internal/imaging/exiftest"
)

func TestBuiltPhotosReadBack(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, taken := range []string{"", "2024:05:01 10:20:30"} {
			photo := exiftest.WithEXIF(exiftest.PlainJPEG(), exiftest.TIFF(order, -33.8568, 151.2153, taken))
			meta, err := imaging.ReadMetadata(bytes.NewReader(photo))
			if err != nil || !meta.HasLocation || meta.Lat != -33.8568 || meta.Lng != 151.2153 {
				t.Fatalf("%v %q: %+v %v", order, taken, meta, err)
			}
			if (meta.Taken != "") != (taken != "") {
				t.Fatalf("taken = %q for %q", meta.Taken, taken)
			}
		}
	}
	if meta, _ := imaging.ReadMetadata(bytes.NewReader(exiftest.JPEG(1.5, -2.5, ""))); meta.Lat != 1.5 || meta.Lng != -2.5 {
		t.Fatalf("JPEG: %+v", meta)
	}
}
