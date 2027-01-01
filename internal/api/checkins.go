package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/geocode"
	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/store"
)

const (
	checkinNameMaxRunes    = 100
	checkinNoteMaxRunes    = 2000
	checkinAddressMaxRunes = 500
	checkinTimeLayout      = "2006-01-02 15:04:05"
)

type checkinRequest struct {
	// Lat and Lng are WGS84 degrees; both are required.
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
	// Time is the local time at the place. Omitted, a new check-in happens
	// now by the server's clock and an existing one keeps its time.
	Time string `json:"time"`
	Name string `json:"name"`
	Note string `json:"note"`
	// Address is what a map service calls the place. Omitted, an existing
	// check-in keeps its address for as long as it stays where it is.
	Address *string `json:"address"`
}

// RegisterCheckinRoutes serves check-ins: places the user recorded by hand,
// listed together with the photos that know where they were taken.
func RegisterCheckinRoutes(e *echo.Echo, s *store.Store, authMiddleware echo.MiddlewareFunc, geocoder *geocode.Geocoder) {
	group := e.Group("/api/v1/checkins", authMiddleware)

	// ?start= and ?end= (YYYY-MM-DD, inclusive) narrow the list; ?source=
	// "manual" or "photo" leaves only that kind. There are no photos for users
	// who turned store.SettingPhotoCheckins off.
	group.GET("", func(c echo.Context) error {
		start, end := c.QueryParam("start"), c.QueryParam("end")
		for _, date := range []string{start, end} {
			if _, err := time.Parse(dateLayout, date); date != "" && err != nil {
				return badRequest("start and end must be YYYY-MM-DD", nil)
			}
		}
		source := c.QueryParam("source")
		if source != "" && source != store.CheckinManual && source != store.CheckinPhoto {
			return badRequest("source must be manual or photo", nil)
		}
		points, err := s.ListCheckinPoints(auth.CurrentUser(c).ID, start, end)
		if err != nil {
			return serverError("Failed to list check-ins", err)
		}
		checkins := make([]store.CheckinPoint, 0, len(points))
		for _, point := range points {
			if source == "" || point.Source == source {
				checkins = append(checkins, point)
			}
		}
		return c.JSON(http.StatusOK, map[string]any{"checkins": checkins})
	})

	// What the place at lat and lng is called, empty when nobody knows; lang is
	// the language to answer in. A POST, as URLs end up in access logs.
	group.POST("/place", func(c echo.Context) error {
		var body struct {
			Lat  *float64 `json:"lat"`
			Lng  *float64 `json:"lng"`
			Lang string   `json:"lang"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		if body.Lat == nil || body.Lng == nil || !validCoordinates(*body.Lat, *body.Lng) {
			return badRequest("lat and lng must be coordinates", nil)
		}
		place, err := geocoder.Reverse(c.Request().Context(), *body.Lat, *body.Lng, body.Lang)
		if err != nil {
			// The coordinates are left out: a log is no place for them.
			logger.Warn("[checkins] address look-up failed: %v", withoutURL(err))
			return echo.NewHTTPError(http.StatusBadGateway, "Failed to look up the address")
		}
		return c.JSON(http.StatusOK, place)
	})

	group.POST("", func(c echo.Context) error {
		checkin, _, err := bindCheckin(c)
		if err != nil {
			return err
		}
		if checkin.Time == "" {
			checkin.Time = time.Now().Format(checkinTimeLayout)
		}
		return saveCheckin(c, s, checkin)
	})

	group.GET("/:id", func(c echo.Context) error {
		checkin, err := s.GetCheckin(auth.CurrentUser(c).ID, c.PathParam("id"))
		if err != nil {
			return checkinError(err, "Failed to load check-in")
		}
		return c.JSON(http.StatusOK, checkinResponse(checkin))
	})

	group.PUT("/:id", func(c echo.Context) error {
		checkin, hasAddress, err := bindCheckin(c)
		if err != nil {
			return err
		}
		checkin.ID = c.PathParam("id")
		if checkin.Time == "" || !hasAddress {
			current, err := s.GetCheckin(checkin.Owner, checkin.ID)
			if err != nil {
				return checkinError(err, "Failed to load check-in")
			}
			if checkin.Time == "" {
				checkin.Time = current.Time
			}
			if !hasAddress && checkin.Lat == current.Lat && checkin.Lng == current.Lng {
				checkin.Address = current.Address
			}
		}
		return saveCheckin(c, s, checkin)
	})

	group.DELETE("/:id", func(c echo.Context) error {
		if err := s.DeleteCheckin(auth.CurrentUser(c).ID, c.PathParam("id")); err != nil {
			return checkinError(err, "Failed to delete check-in")
		}
		return c.NoContent(http.StatusNoContent)
	})
}

func saveCheckin(c echo.Context, s *store.Store, checkin *store.Checkin) error {
	saved, err := s.SaveCheckin(checkin)
	if err != nil {
		return checkinError(err, "Failed to save check-in")
	}
	return c.JSON(http.StatusOK, checkinResponse(saved))
}

func checkinResponse(checkin *store.Checkin) store.CheckinPoint {
	return store.CheckinPoint{Checkin: *checkin, Source: store.CheckinManual}
}

// withoutURL drops the address requested from an error, and with it the
// coordinates.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

func validCoordinates(lat, lng float64) bool {
	return lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180
}

// bindCheckin also reports whether the request says what the address is.
func bindCheckin(c echo.Context) (*store.Checkin, bool, error) {
	var body checkinRequest
	if err := c.Bind(&body); err != nil {
		return nil, false, badRequest("Invalid request body", err)
	}
	if body.Lat == nil || body.Lng == nil {
		return nil, false, badRequest("lat and lng are required", nil)
	}
	if !validCoordinates(*body.Lat, *body.Lng) {
		return nil, false, badRequest("lat or lng is out of range", nil)
	}
	at, ok := parseCheckinTime(body.Time)
	if !ok {
		return nil, false, badRequest("time must be YYYY-MM-DD HH:MM:SS", nil)
	}
	name, note := strings.TrimSpace(body.Name), strings.TrimSpace(body.Note)
	if utf8.RuneCountInString(name) > checkinNameMaxRunes {
		return nil, false, badRequest("name is too long", nil)
	}
	if utf8.RuneCountInString(note) > checkinNoteMaxRunes {
		return nil, false, badRequest("note is too long", nil)
	}
	address := ""
	if body.Address != nil {
		address = strings.TrimSpace(*body.Address)
	}
	if utf8.RuneCountInString(address) > checkinAddressMaxRunes {
		return nil, false, badRequest("address is too long", nil)
	}
	return &store.Checkin{Owner: auth.CurrentUser(c).ID, Lat: *body.Lat, Lng: *body.Lng, Time: at, Name: name, Address: address, Note: note}, body.Address != nil, nil
}

// parseCheckinTime normalizes a local time, also as <input type=
// "datetime-local"> writes it. An empty one stays empty.
func parseCheckinTime(value string) (string, bool) {
	value = strings.Replace(strings.TrimSpace(value), "T", " ", 1)
	if value == "" {
		return "", true
	}
	for _, layout := range []string{checkinTimeLayout, "2006-01-02 15:04"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at.Format(checkinTimeLayout), true
		}
	}
	return "", false
}

func checkinError(err error, message string) error {
	if errors.Is(err, store.ErrNotFound) {
		return notFound("Check-in not found")
	}
	return serverError(message, err)
}
