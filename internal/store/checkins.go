package store

import (
	"database/sql"
	"sort"
)

// Check-ins ("打卡") record that the user was at a place at some time. Photos
// that know where they were taken count as check-ins too; those are derived
// from the media library (see MediaPoints) and never stored here.

// Checkin is a place the user checked in at by hand.
type Checkin struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	// Lat and Lng are WGS84 degrees.
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
	// Time is the local wall-clock time at the place ("2006-01-02 15:04:05"),
	// like a photo's Taken.
	Time string `json:"time"`
	// Date is the day of Time, and so the diary entry the check-in is with.
	Date string `json:"date"`
	Name string `json:"name"`
	// Address is what a map service calls the place; empty when unknown.
	Address string `json:"address"`
	Note    string `json:"note"`
	Created string `json:"created"`
	Updated string `json:"updated"`
}

// SettingPhotoCheckins is whether located photos count as check-ins (on unless
// turned off). As nothing is stored for them, it works for old photos as well.
const SettingPhotoCheckins = "checkins.from_photos"

// Where a CheckinPoint comes from.
const (
	CheckinManual = "manual"
	CheckinPhoto  = "photo"
)

// CheckinPoint is any check-in: one made by hand, or a located photo.
type CheckinPoint struct {
	Checkin
	Source string `json:"source"`
	// Photo is set when Source is CheckinPhoto; ID is then the media ID.
	Photo *MediaPoint `json:"photo,omitempty"`
}

func migrateCheckinSchema(db *sql.DB) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS checkins (
			address TEXT DEFAULT '' NOT NULL,
			created TEXT NOT NULL,
			id TEXT PRIMARY KEY NOT NULL,
			lat REAL NOT NULL,
			lng REAL NOT NULL,
			name TEXT DEFAULT '' NOT NULL,
			note TEXT DEFAULT '' NOT NULL,
			owner TEXT NOT NULL,
			time TEXT NOT NULL,
			updated TEXT NOT NULL,
			FOREIGN KEY(owner) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_checkins_owner_time ON checkins(owner, time)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	// Check-ins had no address at first.
	exists, err := columnExists(db, "checkins", "address")
	if err != nil || exists {
		return err
	}
	_, err = db.Exec(`ALTER TABLE checkins ADD COLUMN address TEXT DEFAULT '' NOT NULL`)
	return err
}

const checkinColumns = `id, owner, lat, lng, time, substr(time, 1, 10), name, address, note, created, updated`

func scanCheckin(row rowScanner) (*Checkin, error) {
	c := &Checkin{}
	if err := row.Scan(&c.ID, &c.Owner, &c.Lat, &c.Lng, &c.Time, &c.Date, &c.Name, &c.Address, &c.Note, &c.Created, &c.Updated); err != nil {
		return nil, err
	}
	return c, nil
}

// ListCheckins returns owner's own check-ins from start to end (YYYY-MM-DD,
// inclusive), newest first. An empty bound leaves that side open.
func (s *Store) ListCheckins(owner, start, end string) ([]*Checkin, error) {
	rows, err := s.DB.Query(`SELECT `+checkinColumns+` FROM checkins
		WHERE owner = ? AND (? = '' OR substr(time, 1, 10) >= ?) AND (? = '' OR substr(time, 1, 10) <= ?)
		ORDER BY time DESC, id DESC`, owner, start, start, end, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checkins := make([]*Checkin, 0)
	for rows.Next() {
		c, err := scanCheckin(rows)
		if err != nil {
			return nil, err
		}
		checkins = append(checkins, c)
	}
	return checkins, rows.Err()
}

// PhotoCheckins reports whether owner's located photos count as check-ins.
func (s *Store) PhotoCheckins(owner string) (bool, error) {
	return s.enabledSetting(owner, SettingPhotoCheckins)
}

// ListCheckinPoints returns owner's check-ins, located photos included, from
// start to end like ListCheckins, newest first. Photos are left out for users
// who turned SettingPhotoCheckins off.
func (s *Store) ListCheckinPoints(owner, start, end string) ([]CheckinPoint, error) {
	manual, err := s.ListCheckins(owner, start, end)
	if err != nil {
		return nil, err
	}
	withPhotos, err := s.PhotoCheckins(owner)
	if err != nil {
		return nil, err
	}
	var photos []MediaPoint
	if withPhotos {
		if photos, err = s.MediaPoints(owner); err != nil {
			return nil, err
		}
	}
	points := make([]CheckinPoint, 0, len(manual)+len(photos))
	for _, c := range manual {
		points = append(points, CheckinPoint{Checkin: *c, Source: CheckinManual})
	}
	for i := range photos {
		p := &photos[i]
		// The photo's day as the map shows it: its entry's, else the day it
		// was taken, else uploaded.
		date := p.Date
		if date == "" {
			date = DateOnly(p.Taken)
		}
		if date == "" {
			date = DateOnly(p.Created)
		}
		if (start != "" && date < start) || (end != "" && date > end) {
			continue
		}
		points = append(points, CheckinPoint{
			Checkin: Checkin{ID: p.ID, Owner: owner, Lat: p.Lat, Lng: p.Lng, Time: p.Taken, Date: date, Created: p.Created, Updated: p.Created},
			Source:  CheckinPhoto,
			Photo:   p,
		})
	}
	sort.SliceStable(points, func(i, j int) bool {
		if points[i].Date != points[j].Date {
			return points[i].Date > points[j].Date
		}
		return points[i].Time > points[j].Time
	})
	return points, nil
}

// GetCheckin returns one of owner's own check-ins, or ErrNotFound.
func (s *Store) GetCheckin(owner, id string) (*Checkin, error) {
	return scanCheckin(s.DB.QueryRow(`SELECT `+checkinColumns+` FROM checkins WHERE owner = ? AND id = ?`, owner, id))
}

// SaveCheckin creates c when its ID is empty and updates it otherwise; the
// date and timestamps are filled in.
func (s *Store) SaveCheckin(c *Checkin) (*Checkin, error) {
	now := nowString()
	id := c.ID
	if id == "" {
		var err error
		if id, err = GenerateID(); err != nil {
			return nil, err
		}
		if _, err := s.DB.Exec(`INSERT INTO checkins(id, owner, lat, lng, time, name, address, note, created, updated) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, c.Owner, c.Lat, c.Lng, c.Time, c.Name, c.Address, c.Note, now, now); err != nil {
			return nil, err
		}
	} else {
		result, err := s.DB.Exec(`UPDATE checkins SET lat = ?, lng = ?, time = ?, name = ?, address = ?, note = ?, updated = ? WHERE owner = ? AND id = ?`,
			c.Lat, c.Lng, c.Time, c.Name, c.Address, c.Note, now, c.Owner, id)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	return s.GetCheckin(c.Owner, id)
}

// DeleteCheckin removes one of owner's own check-ins.
func (s *Store) DeleteCheckin(owner, id string) error {
	result, err := s.DB.Exec(`DELETE FROM checkins WHERE owner = ? AND id = ?`, owner, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
