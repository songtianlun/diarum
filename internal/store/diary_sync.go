package store

import (
	"context"
	"database/sql"
	"errors"
)

// ErrDiaryConflict reports that an entry changed since the version a sync
// client based its edit on.
var ErrDiaryConflict = errors.New("diary changed since the given version")

// DiaryVersion identifies one entry's current state without its content.
type DiaryVersion struct {
	ID      string `json:"id"`
	Date    string `json:"date"`
	Updated string `json:"updated"`
}

// ListDiaryVersions returns the version of every entry owner has, newest
// date first. An entry missing from it no longer exists.
func (s *Store) ListDiaryVersions(owner string) ([]DiaryVersion, error) {
	rows, err := s.DB.Query(`SELECT id, date, updated FROM diaries WHERE owner = ? ORDER BY date DESC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := make([]DiaryVersion, 0)
	for rows.Next() {
		var v DiaryVersion
		if err := rows.Scan(&v.ID, &v.Date, &v.Updated); err != nil {
			return nil, err
		}
		v.Date = DateOnly(v.Date)
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

// SyncDiary saves an entry only if its current version is still base (the
// "updated" value the client last saw, "" for an entry it believes does not
// exist). Otherwise nothing is written and it returns ErrDiaryConflict with
// the current entry, or nil when the entry is gone.
//
// Saving the state the entry already has succeeds whatever base is, without
// writing: a client whose earlier save went through but whose answer got
// lost can simply repeat it.
func (s *Store) SyncDiary(owner, date, base, content, mood, weather string) (before, after *Diary, err error) {
	current, err := s.diaryOn(s.DB, owner, date)
	if err != nil {
		return nil, nil, err
	}
	if current != nil && current.Content == content && current.Mood == mood && current.Weather == weather {
		return current, current, nil
	}
	after, _, err = s.saveDiaryIf(owner, date, content, mood, weather, false, func(tx *sql.Tx) error {
		if before, err = s.diaryOn(tx, owner, date); err != nil {
			return err
		}
		return checkDiaryBase(before, base)
	})
	if errors.Is(err, ErrDiaryConflict) {
		return before, before, err
	}
	return before, after, err
}

// SyncDeleteDiary deletes an entry only if its current version is still
// base. An entry that is already gone counts as deleted. On ErrDiaryConflict
// the current entry is returned.
func (s *Store) SyncDeleteDiary(owner, date, base string) (*Diary, error) {
	var current *Diary
	limit := s.DiarySnapshotLimit(owner)
	err := s.Transaction(context.Background(), func(tx *sql.Tx) error {
		var err error
		if current, err = s.diaryOn(tx, owner, date); err != nil || current == nil {
			return err
		}
		if err := checkDiaryBase(current, base); err != nil {
			return err
		}
		return s.deleteDiary(tx, current, limit)
	})
	if err == nil && current != nil {
		s.noteDiaryWrite(owner)
	}
	return current, err
}

func checkDiaryBase(current *Diary, base string) error {
	version := ""
	if current != nil {
		version = current.Updated
	}
	if version != base {
		return ErrDiaryConflict
	}
	return nil
}

// diaryOn returns owner's entry for date, or nil if there is none.
func (s *Store) diaryOn(q interface {
	QueryRow(query string, args ...any) *sql.Row
}, owner, date string) (*Diary, error) {
	start, end := dayRange(date)
	diary, err := scanDiary(q.QueryRow(`SELECT content, created, date, id, mood, owner, updated, weather, tags FROM diaries WHERE date >= ? AND date <= ? AND owner = ? LIMIT 1`, start, end, owner))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return diary, err
}
