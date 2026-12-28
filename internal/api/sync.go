package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/store"
)

// maxSyncPull caps how many entries one pull may ask for.
const maxSyncPull = 100

// RegisterSyncRoutes registers the endpoints of clients that keep a full
// copy of the diary, such as the iOS app: compare versions, fetch what
// changed, and send edits back without overwriting newer ones.
//
// A pull copies entries to a device rather than showing them to someone, so
// it does not count as a visit to each entry; the audit trail records which
// dates were copied.
func RegisterSyncRoutes(e *echo.Echo, s *store.Store, authMiddleware echo.MiddlewareFunc, onDiaryChanged func(string)) {
	group := e.Group("/api/v1/sync", authMiddleware)

	// The version of every entry. "cursor" stands for the whole list: sent
	// back as ?cursor=, an unchanged diary answers without the list.
	group.GET("/manifest", func(c echo.Context) error {
		versions, err := s.ListDiaryVersions(auth.CurrentUser(c).ID)
		if err != nil {
			return serverError("Failed to list diaries", err)
		}
		hash := sha256.New()
		for _, v := range versions {
			hash.Write([]byte(v.ID + "|" + v.Date + "|" + v.Updated + "\n"))
		}
		cursor := hex.EncodeToString(hash.Sum(nil)[:16])
		c.Response().Header().Set("Cache-Control", "no-store")
		if c.QueryParam("cursor") == cursor {
			return c.JSON(http.StatusOK, map[string]any{"cursor": cursor, "unchanged": true})
		}
		return c.JSON(http.StatusOK, map[string]any{"cursor": cursor, "unchanged": false, "entries": versions})
	})

	// The entries for up to maxSyncPull dates; dates without one are left out.
	group.POST("/pull", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var body struct {
			Dates []string `json:"dates"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		if len(body.Dates) > maxSyncPull {
			return badRequest("Too many dates in one request", nil)
		}
		diaries := make([]*store.Diary, 0, len(body.Dates))
		for _, date := range body.Dates {
			if _, err := time.Parse(dateLayout, date); err != nil {
				return badRequest("invalid date", err)
			}
			diary, err := s.FindDiaryByDate(user.ID, date)
			if store.IsNoRows(err) {
				continue
			}
			if err != nil {
				return serverError("Failed to read diary", err)
			}
			diaries = append(diaries, diary)
		}
		if len(diaries) > 0 {
			recordAudit(c, audit.ActionDiaryView, "sync", map[string]any{"dates": diaryDates(diaries)})
		}
		entries := make([]map[string]any, 0, len(diaries))
		for _, diary := range diaries {
			entries = append(entries, diaryResponse(diary, store.DateOnly(diary.Date), true))
		}
		return c.JSON(http.StatusOK, map[string]any{"entries": entries})
	})

	// Saves (or deletes) one entry if it still is at version "base". If not,
	// answers 409 with the current entry, null when it was deleted, for the
	// client to merge.
	group.POST("/push", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var body struct {
			Date    string `json:"date"`
			Base    string `json:"base"`
			Content string `json:"content"`
			Mood    string `json:"mood"`
			Weather string `json:"weather"`
			Deleted bool   `json:"deleted"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		if _, err := time.Parse(dateLayout, body.Date); err != nil {
			return badRequest("invalid date", err)
		}

		conflict := func(current *store.Diary) error {
			var entry any
			if current != nil {
				entry = diaryResponse(current, body.Date, true)
			}
			return c.JSON(http.StatusConflict, map[string]any{"message": "The entry changed on the server", "entry": entry})
		}

		if body.Deleted {
			deleted, err := s.SyncDeleteDiary(user.ID, body.Date, body.Base)
			if errors.Is(err, store.ErrDiaryConflict) {
				return conflict(deleted)
			}
			if err != nil {
				return serverError("Failed to delete diary", err)
			}
			if deleted != nil {
				recordAudit(c, audit.ActionDiaryDelete, body.Date, diaryAuditDetail(deleted))
				if onDiaryChanged != nil {
					onDiaryChanged(user.ID)
				}
			}
			return c.JSON(http.StatusOK, map[string]any{"entry": nil})
		}

		before, diary, err := s.SyncDiary(user.ID, body.Date, body.Base, body.Content, body.Mood, body.Weather)
		if errors.Is(err, store.ErrDiaryConflict) {
			return conflict(diary)
		}
		if err != nil {
			return serverError("Failed to save diary", err)
		}
		recordDiarySave(c, user.ID, user.Username, audit.SourceWeb, before, diary)
		if onDiaryChanged != nil && before != diary {
			onDiaryChanged(user.ID)
		}
		return c.JSON(http.StatusOK, map[string]any{"entry": diaryResponse(diary, body.Date, true)})
	})
}
