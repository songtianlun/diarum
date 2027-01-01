package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/imaging/exiftest"
	"github.com/songtianlun/diarum/internal/medialib"
	"github.com/songtianlun/diarum/internal/store"
)

func TestMediaMap(t *testing.T) {
	s := newTestStore(t)
	user := newTestUser(t, s)
	locator := medialib.NewLocator(s)
	e := echo.New()
	auth := authMiddlewareFor(user)
	RegisterMediaRoutes(e, s, auth)
	RegisterMediaMapRoutes(e, s, auth, locator)

	media, code, msg := uploadLivePhoto(t, e, exiftest.JPEG(31.2304, 121.4737, "2024:05:01 10:20:30"), testLiveClip)
	if media == nil {
		t.Fatalf("upload = %d %s", code, msg)
	}
	s.WaitMediaVariants()

	rec := performRequest(t, e, http.MethodGet, "/api/v1/media/map", nil, nil)
	var result struct {
		Points []store.MediaPoint
		Status mediaMapStatus
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET map = %d %s", rec.Code, rec.Body.String())
	}
	if len(result.Points) != 1 || result.Points[0].ID != media.ID || result.Points[0].Lat != 31.2304 || result.Points[0].Live == "" {
		t.Fatalf("points = %+v", result.Points)
	}
	if result.Status.Total != 1 || result.Status.Located != 1 || result.Status.Running || !result.Status.AutoScan || !result.Status.Checkins {
		t.Fatalf("status = %+v", result.Status)
	}

	// An original that went missing is picked up again on request.
	if _, err := s.DB.Exec(`UPDATE media_locations SET status = 'failed', retry_at = '9999'`); err != nil {
		t.Fatal(err)
	}
	if rec = performRequest(t, e, http.MethodPost, "/api/v1/media/map/scan", nil, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("POST scan = %d %s", rec.Code, rec.Body.String())
	}
	locator.Wait()
	rec = performRequest(t, e, http.MethodGet, "/api/v1/media/map/status", nil, nil)
	var status mediaMapStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Located != 1 || status.Failed != 0 {
		t.Fatalf("status = %s", rec.Body.String())
	}

	for _, key := range []string{store.SettingAutoLocate, store.SettingPhotoCheckins} {
		if err := s.SetSetting(user.ID, key, false, false); err != nil {
			t.Fatal(err)
		}
	}
	rec = performRequest(t, e, http.MethodGet, "/api/v1/media/map/status", nil, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.AutoScan || status.Checkins {
		t.Fatalf("status with both settings off = %s", rec.Body.String())
	}

	s.DB.Close()
	for path, method := range map[string]string{"": http.MethodGet, "/status": http.MethodGet, "/scan": http.MethodPost} {
		if rec = performRequest(t, e, method, "/api/v1/media/map"+path, nil, nil); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s %q on a closed store = %d", method, path, rec.Code)
		}
	}
}
