package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/store"
	"github.com/songtianlun/diarum/internal/visits"
)

// RegisterDiaryRoutes registers custom API endpoints for diary operations.
func RegisterDiaryRoutes(e *echo.Echo, s *store.Store, authMiddleware echo.MiddlewareFunc, onDiaryChanged func(string)) {
	group := e.Group("/api/v1/diaries", authMiddleware)

	group.POST("/upsert", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var body struct {
			Date    string `json:"date"`
			Content string `json:"content"`
			Mood    string `json:"mood"`
			Weather string `json:"weather"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		if body.Date == "" {
			return badRequest("date is required", nil)
		}

		// The previous state only feeds the audit trail; skip the read when
		// auditing is off.
		var before *store.Diary
		if auditEnabled(c) {
			start, end := body.Date+" 00:00:00.000Z", body.Date+" 23:59:59.999Z"
			before, _ = s.GetDiaryByDate(user.ID, start, end)
		}
		diary, _, err := s.UpsertDiary(user.ID, body.Date, body.Content, body.Mood, body.Weather)
		if err != nil {
			return badRequest("Failed to save diary", err)
		}
		recordDiarySave(c, user.ID, user.Username, audit.SourceWeb, before, diary)
		if onDiaryChanged != nil {
			onDiaryChanged(user.ID)
		}
		return c.JSON(http.StatusOK, diaryResponseWithImages(s, diary, body.Date))
	})

	group.POST("/append", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var body struct {
			Date      string `json:"date"`
			Content   string `json:"content"`
			Timestamp string `json:"timestamp"`
			// Checkin is the ID of a check-in to write down below the note,
			// which may then be empty.
			Checkin string `json:"checkin"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		body.Date = strings.TrimSpace(body.Date)
		if body.Date == "" {
			return badRequest("date is required", nil)
		}
		if _, err := time.Parse(dateLayout, body.Date); err != nil {
			return badRequest("invalid date", err)
		}
		if strings.TrimSpace(body.Content) == "" && body.Checkin == "" {
			return badRequest("content is required", nil)
		}
		var checkin *store.Checkin
		if body.Checkin != "" {
			var err error
			if checkin, err = s.GetCheckin(user.ID, body.Checkin); err != nil {
				return checkinError(err, "Failed to load check-in")
			}
		}

		before, diary, _, err := s.AppendDiary(user.ID, body.Date, func(existing string) string {
			return appendQuickNoteHTML(existing, body.Content, body.Timestamp, checkin)
		})
		if err != nil {
			return serverError("Failed to append diary", err)
		}
		recordDiarySave(c, user.ID, user.Username, audit.SourceWeb, before, diary)
		if onDiaryChanged != nil {
			onDiaryChanged(user.ID)
		}
		return c.JSON(http.StatusOK, diaryResponseWithImages(s, diary, body.Date))
	})

	group.GET("/by-date/:date", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		dateStr := c.PathParam("date")
		start, end := dateStr+" 00:00:00.000Z", dateStr+" 23:59:59.999Z"
		diary, err := s.GetDiaryByDate(user.ID, start, end)
		if err != nil {
			return c.JSON(http.StatusOK, map[string]any{"date": dateStr, "content": "", "exists": false, "images": []store.DiaryImage{}})
		}
		recordAudit(c, audit.ActionDiaryView, dateStr, diaryAuditDetail(diary))
		trackWebVisit(c, diary, visits.KindView)
		return c.JSON(http.StatusOK, diaryResponseWithImages(s, diary, dateStr))
	})

	group.GET("/exists", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		start := c.QueryParam("start")
		end := c.QueryParam("end")
		if start == "" || end == "" {
			now := time.Now()
			start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
			end = time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		}
		diaries, err := s.ListDiaries(user.ID, start+" 00:00:00.000Z", end+" 23:59:59.999Z", "-date", 0)
		if err != nil {
			return serverError("Failed to query diaries", err)
		}
		dates := make([]string, 0, len(diaries))
		entries := make([]map[string]string, 0, len(diaries))
		for _, diary := range diaries {
			date := store.DateOnly(diary.Date)
			dates = append(dates, date)
			entries = append(entries, map[string]string{"date": date, "mood": diary.Mood, "weather": diary.Weather})
		}
		return c.JSON(http.StatusOK, map[string]any{"dates": dates, "entries": entries})
	})

	group.GET("/stats", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		tz := c.QueryParam("tz")
		loc := time.UTC
		if tz != "" {
			if parsed, err := time.LoadLocation(tz); err == nil {
				loc = parsed
			}
		}
		total := s.CountDiaries(user.ID)
		now := time.Now().In(loc)
		oneYearAgo := now.AddDate(-1, 0, 0).Format("2006-01-02")
		diaries, _ := s.ListDiaries(user.ID, oneYearAgo+" 00:00:00.000Z", "", "-date", 365)
		dateSet := make(map[string]bool, len(diaries))
		for _, diary := range diaries {
			dateSet[store.DateOnly(diary.Date)] = true
		}
		streak := 0
		today := now.Format("2006-01-02")
		yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
		var checkDate time.Time
		if dateSet[today] {
			checkDate = now
		} else if dateSet[yesterday] {
			checkDate = now.AddDate(0, 0, -1)
		}
		for !checkDate.IsZero() {
			if !dateSet[checkDate.Format("2006-01-02")] {
				break
			}
			streak++
			checkDate = checkDate.AddDate(0, 0, -1)
		}
		return c.JSON(http.StatusOK, map[string]any{"total": total, "streak": streak})
	})

	// Everything the statistics page needs, in a single response: headline
	// totals, a dense daily series for the adjustable line chart, and one
	// bucket per calendar year. The client never has to call back to change
	// the chart range.
	group.GET("/word-stats", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		daily, err := dailyWordCounts(s, user.ID)
		if err != nil {
			return serverError("Failed to compute word statistics", err)
		}

		// The client sends its own local date so window boundaries match what
		// the user sees, without depending on a tz database being present.
		today := parseDateParam(c.QueryParam("today"), time.Now().UTC())
		todayStr := today.Format(dateLayout)
		cutoffMonth := today.AddDate(0, -1, 0).Format(dateLayout)
		cutoffHalfYear := today.AddDate(0, -6, 0).Format(dateLayout)
		cutoffYear := today.AddDate(-1, 0, 0).Format(dateLayout)

		totalWords, monthWords, halfYearWords, yearWords := 0, 0, 0, 0
		yearIndex := make(map[int]int)
		yearly := make([]YearWordCount, 0, 8)
		firstDate, lastDate := "", ""

		for _, day := range daily {
			totalWords += day.Words
			if firstDate == "" {
				firstDate = day.Date
			}
			lastDate = day.Date

			if day.Date <= todayStr {
				if day.Date >= cutoffYear {
					yearWords += day.Words
				}
				if day.Date >= cutoffHalfYear {
					halfYearWords += day.Words
				}
				if day.Date >= cutoffMonth {
					monthWords += day.Words
				}
			}

			year, ok := yearFromDate(day.Date)
			if !ok {
				continue
			}
			position, seen := yearIndex[year]
			if !seen {
				yearIndex[year] = len(yearly)
				yearly = append(yearly, YearWordCount{Year: year})
				position = len(yearly) - 1
			}
			yearly[position].Words += day.Words
			yearly[position].Entries++
		}

		yearly = fillMissingYears(yearly, today.Year())

		// Only the initial chart window travels with the overview. Changing the
		// range hits /word-series instead, so we never ship days nobody asked for.
		seriesDays := clampSeriesDays(c.QueryParam("series_days"), defaultDailySeriesDays)
		seriesStart := today.AddDate(0, 0, -(seriesDays - 1))
		series := buildSeriesBetween(daily, seriesStart, today)

		return c.JSON(http.StatusOK, map[string]any{
			"total_words":              totalWords,
			"total_entries":            len(daily),
			"last_month_words":         monthWords,
			"last_six_months_words":    halfYearWords,
			"last_twelve_months_words": yearWords,
			"first_date":               firstDate,
			"last_date":                lastDate,
			"series_start":             seriesStart.Format(dateLayout),
			"series_end":               todayStr,
			"series":                   series,
			"yearly":                   yearly,
		})
	})

	// Daily word counts for one explicit window. Kept separate from the
	// overview so re-ranging the chart costs a small, bounded response and
	// leaves the headline totals alone.
	group.GET("/word-series", func(c echo.Context) error {
		user := auth.CurrentUser(c)

		end := parseDateParam(c.QueryParam("end"), time.Now().UTC())
		start := parseDateParam(c.QueryParam("start"), end.AddDate(0, 0, -(defaultDailySeriesDays-1)))
		if start.After(end) {
			start, end = end, start
		}
		// Trim rather than reject: the reader still gets a usable chart.
		if span := int(end.Sub(start).Hours()/24) + 1; span > maxDailySeriesDays {
			start = end.AddDate(0, 0, -(maxDailySeriesDays - 1))
		}

		daily, err := dailyWordCounts(s, user.ID)
		if err != nil {
			return serverError("Failed to compute word statistics", err)
		}
		series := buildSeriesBetween(daily, start, end)

		total := 0
		for _, words := range series {
			total += words
		}
		return c.JSON(http.StatusOK, map[string]any{
			"start":  start.Format(dateLayout),
			"end":    end.Format(dateLayout),
			"series": series,
			"total":  total,
		})
	})

	group.GET("/search", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		query := c.QueryParam("q")
		if query == "" {
			return badRequest("Query parameter 'q' is required", nil)
		}
		diaries, err := s.SearchDiaries(user.ID, query, 50)
		if err != nil {
			return serverError("Search failed", err)
		}
		recordAudit(c, audit.ActionDiarySearch, "", map[string]any{"query": query, "results": len(diaries), "dates": diaryDates(diaries)})
		results := make([]map[string]any, 0, len(diaries))
		for _, diary := range diaries {
			snippet := diary.Content
			if len(snippet) > 200 {
				snippet = snippet[:200] + "..."
			}
			results = append(results, map[string]any{"id": diary.ID, "date": store.DateOnly(diary.Date), "snippet": snippet, "mood": diary.Mood, "weather": diary.Weather})
		}
		return c.JSON(http.StatusOK, map[string]any{"results": results, "total": len(results)})
	})

	group.POST("/by-ids", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var body struct {
			IDs []string `json:"ids"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		result := make([]map[string]any, 0, len(body.IDs))
		for _, id := range body.IDs {
			diary, err := s.GetDiaryByID(id)
			if err != nil || diary.Owner != user.ID {
				continue
			}
			result = append(result, diaryResponse(diary, store.DateOnly(diary.Date), true))
			recordAudit(c, audit.ActionDiaryView, store.DateOnly(diary.Date), diaryAuditDetail(diary))
			trackWebVisit(c, diary, visits.KindView)
		}
		return c.JSON(http.StatusOK, map[string]any{"diaries": result})
	})

	group.GET("/recent", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		limit := 5
		if raw := c.QueryParam("limit"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				limit = parsed
			}
		}
		if limit <= 0 {
			limit = 5
		}
		if limit > 100 {
			limit = 100
		}
		diaries, err := s.ListDiaries(user.ID, "", "", "-date", limit)
		if err != nil {
			return badRequest("Failed to fetch recent diaries", err)
		}
		if len(diaries) > 0 {
			recordAudit(c, audit.ActionDiaryView, "recent", map[string]any{"dates": diaryDates(diaries)})
		}
		result := make([]map[string]any, 0, len(diaries))
		for _, diary := range diaries {
			result = append(result, map[string]any{"id": diary.ID, "date": store.DateOnly(diary.Date), "content": diary.Content})
		}
		return c.JSON(http.StatusOK, map[string]any{"diaries": result})
	})

	// "On this day": entries sharing today's month and day from earlier years.
	// Registered before the "/:id" route below so the literal path wins.
	group.GET("/on-this-day", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		// The client sends its local date; deriving it server-side would show
		// the wrong day to users whose timezone differs from the server's.
		dateStr := c.QueryParam("date")
		if dateStr == "" {
			dateStr = time.Now().Format("2006-01-02")
		}
		ref, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return badRequest("invalid date", err)
		}
		limit := 5
		if raw := c.QueryParam("limit"); raw != "" {
			if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 {
				limit = parsed
			}
		}
		if limit > onThisDayMaxYears {
			limit = onThisDayMaxYears
		}

		// Exclude the current year, and look no further back than 10 years.
		maxYear := ref.Year() - 1
		minYear := ref.Year() - onThisDayMaxYears
		diaries, err := s.ListDiariesByMonthDay(user.ID, ref.Format("01-02"), minYear, maxYear, limit)
		if err != nil {
			return serverError("Failed to fetch on-this-day diaries", err)
		}

		if len(diaries) > 0 {
			recordAudit(c, audit.ActionDiaryView, "on-this-day", map[string]any{"dates": diaryDates(diaries), "preview": true})
		}
		entries := make([]map[string]any, 0, len(diaries))
		for _, diary := range diaries {
			date := store.DateOnly(diary.Date)
			year, convErr := strconv.Atoi(date[:4])
			if convErr != nil {
				continue
			}
			entries = append(entries, map[string]any{
				"id":       diary.ID,
				"date":     date,
				"yearsAgo": ref.Year() - year,
				"mood":     diary.Mood,
				"weather":  diary.Weather,
				// Only a preview travels: full entries can embed base64 images,
				// and the overview card never renders more than two lines.
				"preview": diaryPreview(diary.Content, onThisDayPreviewChars),
			})
		}
		return c.JSON(http.StatusOK, map[string]any{"entries": entries})
	})

	// Diary history. The upsert route above archives the state it replaces,
	// so these only read snapshots back and restore one.
	group.GET("/by-date/:date/history", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		dateStr := c.PathParam("date")
		if _, err := time.Parse(dateLayout, dateStr); err != nil {
			return badRequest("invalid date", err)
		}
		revisions, err := s.ListDiaryRevisions(user.ID, dateStr)
		if err != nil {
			return serverError("Failed to fetch diary history", err)
		}
		items := make([]map[string]any, 0, len(revisions))
		for _, revision := range revisions {
			items = append(items, map[string]any{
				"id":      revision.ID,
				"date":    revision.Date,
				"mood":    revision.Mood,
				"weather": revision.Weather,
				"saved":   revision.Saved,
				"created": revision.Created,
				// Content can embed base64 images; the list only needs a
				// preview, and the full version is fetched when selected.
				"preview": diaryPreview(revision.Content, historyPreviewChars),
				"words":   CountWords(revision.Content),
			})
		}
		return c.JSON(http.StatusOK, map[string]any{
			"date":      dateStr,
			"limit":     s.DiarySnapshotLimit(user.ID),
			"revisions": items,
		})
	})

	group.GET("/revisions/:id", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		revision, err := s.GetDiaryRevision(user.ID, c.PathParam("id"))
		if err != nil {
			return notFound("Revision not found")
		}
		recordAudit(c, audit.ActionDiaryView, revision.Date, map[string]any{"revision": revision.ID, "saved": revision.Saved, "words": CountWords(revision.Content)})
		trackVisitDate(c, user.ID, "", revision.Date, visits.KindRevision, visits.SourceWeb, user.ID, user.Username)
		return c.JSON(http.StatusOK, revision)
	})

	group.POST("/revisions/:id/restore", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		diary, err := s.RestoreDiaryRevision(user.ID, c.PathParam("id"))
		if store.IsNoRows(err) {
			return notFound("Revision not found")
		}
		if err != nil {
			return serverError("Failed to restore revision", err)
		}
		detail := diaryAuditDetail(diary)
		detail["revision"] = c.PathParam("id")
		recordAudit(c, audit.ActionDiaryRestore, store.DateOnly(diary.Date), detail)
		if onDiaryChanged != nil {
			onDiaryChanged(user.ID)
		}
		return c.JSON(http.StatusOK, diaryResponseWithImages(s, diary, store.DateOnly(diary.Date)))
	})

	group.GET("/:id", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		diary, err := s.GetDiaryByID(c.PathParam("id"))
		if err != nil {
			return notFound("Diary not found")
		}
		if diary.Owner != user.ID {
			return forbidden("Access denied")
		}
		recordAudit(c, audit.ActionDiaryView, store.DateOnly(diary.Date), diaryAuditDetail(diary))
		trackWebVisit(c, diary, visits.KindView)
		return c.JSON(http.StatusOK, diaryResponseWithImages(s, diary, store.DateOnly(diary.Date)))
	})

	group.DELETE("/:id", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		var deleted *store.Diary
		if auditEnabled(c) {
			if diary, err := s.GetDiaryByID(c.PathParam("id")); err == nil && diary.Owner == user.ID {
				deleted = diary
			}
		}
		if err := s.DeleteDiary(c.PathParam("id"), user.ID); err != nil {
			return notFound("Diary not found")
		}
		if deleted != nil {
			recordAudit(c, audit.ActionDiaryDelete, store.DateOnly(deleted.Date), diaryAuditDetail(deleted))
		} else {
			recordAudit(c, audit.ActionDiaryDelete, "", map[string]any{"id": c.PathParam("id")})
		}
		if onDiaryChanged != nil {
			onDiaryChanged(user.ID)
		}
		return c.JSON(http.StatusOK, map[string]any{"success": true})
	})
}

// diaryResponseWithImages is diaryResponse plus the images the entry shows,
// as recorded when it was saved: each URL once, with whether Diarum stores
// it (local or S3) or it is external.
func diaryResponseWithImages(s *store.Store, diary *store.Diary, date string) map[string]any {
	response := diaryResponse(diary, date, true)
	images, err := s.DiaryImages(diary.ID)
	if err != nil {
		images = store.ExtractDiaryImages(diary.Content)
	}
	response["images"] = images
	return response
}

func diaryResponse(diary *store.Diary, date string, exists bool) map[string]any {
	return map[string]any{
		"id":      diary.ID,
		"date":    date,
		"content": diary.Content,
		"mood":    diary.Mood,
		"weather": diary.Weather,
		"owner":   diary.Owner,
		"created": diary.Created,
		"updated": diary.Updated,
		"exists":  exists,
	}
}

const (
	// How many years back the "on this day" lookback reaches, and how long a
	// preview may get before it is ellipsised.
	onThisDayMaxYears     = 10
	onThisDayPreviewChars = 120
	historyPreviewChars   = 160
)

// diaryPreview renders diary HTML as a short plain-text excerpt, counting
// runes so multi-byte text is not cut mid-character.
func diaryPreview(content string, max int) string {
	text := strings.Join(strings.Fields(stripHTMLToText(content)), " ")
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}

// diaryDates lists the dates of the given entries, for audit details.
func diaryDates(diaries []*store.Diary) []string {
	dates := make([]string, 0, len(diaries))
	for _, diary := range diaries {
		dates = append(dates, store.DateOnly(diary.Date))
	}
	return dates
}
