package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/songtianlun/diarum/internal/imaging/exiftest"
)

func TestCheckins(t *testing.T) {
	s := newTestStore(t)
	user := newTestUser(t, s)
	other := newTestUser(t, s)

	first, err := s.SaveCheckin(&Checkin{Owner: user.ID, Lat: 31.2, Lng: 121.4, Time: "2024-05-01 09:00:00", Name: "Cafe", Note: "latte"})
	if err != nil || first.ID == "" || first.Date != "2024-05-01" || first.Name != "Cafe" || first.Note != "latte" {
		t.Fatalf("create: %+v %v", first, err)
	}
	if _, err := s.SaveCheckin(&Checkin{Owner: user.ID, Lat: 1, Lng: 2, Time: "2024-05-03 23:59:59"}); err != nil {
		t.Fatal(err)
	}
	first.Time = "2024-05-02 08:00:00"
	if moved, err := s.SaveCheckin(first); err != nil || moved.Date != "2024-05-02" || moved.ID != first.ID {
		t.Fatalf("update: %+v %v", moved, err)
	}

	// Nobody else can see, change or delete it.
	if _, err := s.GetCheckin(other.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign get: %v", err)
	}
	if _, err := s.SaveCheckin(&Checkin{ID: first.ID, Owner: other.ID, Time: "2024-01-01 00:00:00"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign update: %v", err)
	}
	if err := s.DeleteCheckin(other.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}

	for _, tc := range []struct {
		start, end string
		want       int
	}{{"", "", 2}, {"2024-05-03", "", 1}, {"", "2024-05-02", 1}, {"2024-05-03", "2024-05-03", 1}, {"2025-01-01", "", 0}} {
		if list, err := s.ListCheckins(user.ID, tc.start, tc.end); err != nil || len(list) != tc.want {
			t.Fatalf("list %q..%q: %d %v, want %d", tc.start, tc.end, len(list), err, tc.want)
		}
	}

	// Located photos are check-ins as well, on the day they were taken.
	photo := newStoredMedia(t, s, user.ID, "photo.jpg", exiftest.JPEG(31.2304, 121.4737, "2024:05:02 10:20:30"))
	undated := newStoredMedia(t, s, user.ID, "undated.jpg", exiftest.JPEG(1, 1, ""))
	s.QueueMediaVariants(photo)
	s.QueueMediaVariants(undated)
	s.WaitMediaVariants()
	points, err := s.ListCheckinPoints(user.ID, "", "")
	if err != nil || len(points) != 4 || points[0].ID != undated.ID || points[0].Date == "" {
		t.Fatalf("all points: %+v %v", points, err)
	}
	if err := s.SetSetting(user.ID, SettingPhotoCheckins, false, false); err != nil {
		t.Fatal(err)
	}
	if manual, err := s.ListCheckinPoints(user.ID, "", ""); err != nil || len(manual) == 0 || len(manual) >= len(points) ||
		slices.ContainsFunc(manual, func(p CheckinPoint) bool { return p.Source != CheckinManual }) {
		t.Fatalf("without photos = %+v, %v", manual, err)
	}
	if err := s.SetSetting(user.ID, SettingPhotoCheckins, true, false); err != nil {
		t.Fatal(err)
	}
	points, err = s.ListCheckinPoints(user.ID, "2024-05-02", "2024-05-02")
	if err != nil || len(points) != 2 {
		t.Fatalf("points of a day: %+v %v", points, err)
	}
	if p := points[0]; p.Source != CheckinPhoto || p.ID != photo.ID || p.Photo == nil || p.Time != "2024-05-02 10:20:30" {
		t.Fatalf("photo point: %+v", p)
	}
	if p := points[1]; p.Source != CheckinManual || p.ID != first.ID || p.Photo != nil {
		t.Fatalf("manual point: %+v", p)
	}

	if err := s.DeleteCheckin(user.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCheckin(&Checkin{Owner: "nobody", Time: "2024-01-01 00:00:00"}); err == nil {
		t.Fatal("check-in for a missing owner")
	}

	if _, err := s.DB.Exec(`DROP TABLE media_locations`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListCheckinPoints(user.ID, "", ""); err == nil {
		t.Fatal("points without photo locations")
	}
	_ = s.Close()
	if _, err := s.ListCheckinPoints(user.ID, "", ""); err == nil {
		t.Fatal("ListCheckinPoints on closed store")
	}
	if _, err := s.SaveCheckin(first); err == nil {
		t.Fatal("SaveCheckin on closed store")
	}
	if err := s.DeleteCheckin(user.ID, first.ID); err == nil {
		t.Fatal("DeleteCheckin on closed store")
	}
	if err := migrateCheckinSchema(s.DB); err == nil {
		t.Fatal("migrateCheckinSchema on closed store")
	}
}

func TestMigrateCheckinAddress(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.DB.Exec(`ALTER TABLE checkins DROP COLUMN address`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateCheckinSchema(s.DB); err != nil {
			t.Fatal(err)
		}
	}
	if exists, err := columnExists(s.DB, "checkins", "address"); err != nil || !exists {
		t.Fatalf("address column: %v %v", exists, err)
	}
}
