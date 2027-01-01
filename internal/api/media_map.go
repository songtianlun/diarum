package api

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/medialib"
	"github.com/songtianlun/diarum/internal/store"
)

// mediaMapStatus tells how far reading the photos' locations is.
type mediaMapStatus struct {
	store.LocationStats
	Running bool `json:"running"`
	// AutoScan and Checkins are the user's settings: whether photos are read
	// in the background, and whether located ones count as check-ins.
	AutoScan bool `json:"auto_scan"`
	Checkins bool `json:"checkins"`
}

// RegisterMediaMapRoutes serves the photo map: the caller's photos that know
// where they were taken.
func RegisterMediaMapRoutes(e *echo.Echo, s *store.Store, authMiddleware echo.MiddlewareFunc, locator *medialib.Locator) {
	group := e.Group("/api/v1/media/map", authMiddleware)

	status := func(userID string) (mediaMapStatus, error) {
		// Asked first: a run ending in between then shows as still running,
		// never as finished with outdated counts.
		running := locator.Running(userID)
		stats, err := s.LocationStats(userID)
		if err != nil {
			return mediaMapStatus{}, err
		}
		autoScan, err := s.AutoLocate(userID)
		if err != nil {
			return mediaMapStatus{}, err
		}
		checkins, err := s.PhotoCheckins(userID)
		return mediaMapStatus{LocationStats: stats, Running: running, AutoScan: autoScan, Checkins: checkins}, err
	}

	// All points at once, each a few dozen bytes: the page filters by time
	// without asking again.
	group.GET("", func(c echo.Context) error {
		user := auth.CurrentUser(c)
		current, err := status(user.ID)
		if err != nil {
			return serverError("Failed to load photo map", err)
		}
		points, err := s.MediaPoints(user.ID)
		if err != nil {
			return serverError("Failed to load photo map", err)
		}
		return c.JSON(http.StatusOK, map[string]any{"points": points, "status": current})
	})

	group.GET("/status", func(c echo.Context) error {
		current, err := status(auth.CurrentUser(c).ID)
		if err != nil {
			return serverError("Failed to load photo map status", err)
		}
		return c.JSON(http.StatusOK, current)
	})

	// Starts reading outstanding photos now instead of at the next scheduled
	// run. It outlives the request.
	group.POST("/scan", func(c echo.Context) error {
		if err := locator.Request(context.Background(), auth.CurrentUser(c).ID); err != nil {
			return serverError("Failed to start the photo scan", err)
		}
		return c.JSON(http.StatusAccepted, map[string]any{"success": true})
	})
}
