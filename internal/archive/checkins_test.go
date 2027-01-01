package archive

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/songtianlun/diarum/internal/store"
)

func TestCheckinsRoundTrip(t *testing.T) {
	src := newStore(t)
	user := newUser(t, src)
	for _, c := range []store.Checkin{
		{Lat: 31.230416, Lng: 121.473701, Time: "2024-05-01 10:20:30", Name: "Bund", Address: "Shanghai", Note: "windy"},
		{Lat: 0, Lng: 0, Time: "2020-01-01 00:00:00"},
	} {
		c.Owner = user.ID
		if _, err := src.SaveCheckin(&c); err != nil {
			t.Fatal(err)
		}
	}
	data, stats := exportAll(t, src, user.ID)
	if stats.Checkins != (CountDetail{TotalInSystem: 2, ShouldExport: 2, ActualExported: 2}) {
		t.Fatalf("export stats: %+v", stats.Checkins)
	}

	// The date range applies; leaving them out still counts them.
	opts := AllTime(time.Now())
	opts.Start = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	ranged, err := Export(context.Background(), src, user.ID, opts, &bytes.Buffer{})
	if err != nil || ranged.Checkins != (CountDetail{TotalInSystem: 2, ShouldExport: 1, ActualExported: 1}) {
		t.Fatalf("ranged export: %+v %v", ranged, err)
	}
	opts.IncludeCheckins = false
	without, err := Export(context.Background(), src, user.ID, opts, &bytes.Buffer{})
	if err != nil || without.Checkins != (CountDetail{TotalInSystem: 2}) {
		t.Fatalf("export without check-ins: %+v %v", without, err)
	}

	dst := newStore(t)
	other := newUser(t, dst)
	imported, err := Import(context.Background(), dst, other.ID, zipReader(t, data))
	if err != nil || imported.Checkins.Imported != 2 {
		t.Fatalf("import: %+v %v", imported, err)
	}
	list, _ := dst.ListCheckins(other.ID, "", "")
	if len(list) != 2 || list[0].Name != "Bund" || list[0].Address != "Shanghai" || list[0].Note != "windy" || list[0].Lat != 31.230416 || list[0].Time != "2024-05-01 10:20:30" {
		t.Fatalf("imported: %+v", list)
	}
	again, err := Import(context.Background(), dst, other.ID, zipReader(t, data))
	if err != nil || again.Checkins.Skipped != 2 || again.Checkins.Imported != 0 {
		t.Fatalf("second import: %+v %v", again.Checkins, err)
	}
}

func TestImportCheckinsValidation(t *testing.T) {
	s := newStore(t)
	user := newUser(t, s)
	zr := buildZip(t, map[string][]byte{ManifestName: manifestJSON(t, Data{Version: FormatVersion, Checkins: []Checkin{
		{Time: "2024-05-01"},
		{Time: "2024-05-01 10:00:00", Lat: 100},
		{Time: "2024-05-01 10:00:00", Lat: 10},
	}})})
	stats, err := Import(context.Background(), s, user.ID, zr)
	if err != nil || stats.Checkins != (ImportCounters{Total: 3, Imported: 1, Failed: 2}) {
		t.Fatalf("stats: %+v %v", stats.Checkins, err)
	}
}
