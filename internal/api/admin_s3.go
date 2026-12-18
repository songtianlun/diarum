package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/store"
	"github.com/songtianlun/diarum/internal/systems3"
	"github.com/songtianlun/diarum/internal/visits"
)

type adminS3Routes struct {
	s3      *systems3.Service
	store   *store.Store
	audit   *audit.Logger
	tracker *visits.Tracker
}

// RegisterAdminS3Routes serves the system S3 services (Admin → S3 storage)
// that user images, user backups and the log archives can choose.
func RegisterAdminS3Routes(e *echo.Echo, authMiddleware echo.MiddlewareFunc, s3 *systems3.Service, s *store.Store, l *audit.Logger, t *visits.Tracker) {
	r := &adminS3Routes{s3: s3, store: s, audit: l, tracker: t}
	group := e.Group("/api/v1/admin/s3", authMiddleware, RequireAdmin)
	group.GET("", r.list)
	group.POST("", r.create)
	group.POST("/test", r.test)
	group.PUT("/:id", r.update)
	group.DELETE("/:id", r.remove)
	group.POST("/:id/test", r.testSaved)
}

// systemS3Usage tells what relies on one system S3 service.
type systemS3Usage struct {
	// Audit and Visits: the log archives write to it.
	Audit  bool `json:"audit"`
	Visits bool `json:"visits"`
	// BackupUsers: users whose backups are switched on and go to it.
	BackupUsers int `json:"backup_users"`
	// ImageUsers: users whose new images go to it.
	ImageUsers int `json:"image_users"`
	// ImageFiles and ImageOwners: images already stored on it (trash
	// included), and how many users they belong to.
	ImageFiles  int `json:"image_files"`
	ImageOwners int `json:"image_owners"`
}

// blocks reports whether the use cannot be switched off now.
func (u systemS3Usage) blocks(use string) bool {
	switch use {
	case systems3.UseLogs:
		return u.Audit || u.Visits
	case systems3.UseBackups:
		return u.BackupUsers > 0
	case systems3.UseImages:
		return u.ImageUsers > 0
	}
	return false
}

func (u systemS3Usage) inUse() bool {
	return u.Audit || u.Visits || u.BackupUsers > 0 || u.ImageUsers > 0 || u.ImageFiles > 0
}

type systemS3Entry struct {
	systems3.Entry
	SecretSet  bool              `json:"secret_set"`
	Configured bool              `json:"configured"`
	Paths      map[string]string `json:"paths"`
	Usage      systemS3Usage     `json:"usage"`
}

type systemS3ListResponse struct {
	Services    []systemS3Entry `json:"services"`
	MaxServices int             `json:"max_services"`
}

func settingString(values map[string]any, key string) string {
	if v, ok := values[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func settingBool(values map[string]any, key string) bool {
	switch v := values[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}

// usage works out what relies on every service, keyed by service ID.
func (r *adminS3Routes) usage() (map[string]systemS3Usage, error) {
	out := map[string]systemS3Usage{}
	add := func(id string, f func(u *systemS3Usage)) {
		if id == "" {
			return
		}
		u := out[id]
		f(&u)
		out[id] = u
	}
	if id, ok := r.audit.SystemS3InUse(); ok {
		add(r.s3.ResolveID(id, systems3.UseLogs), func(u *systemS3Usage) { u.Audit = true })
	}
	if id, ok := r.tracker.SystemS3InUse(); ok {
		add(r.s3.ResolveID(id, systems3.UseLogs), func(u *systemS3Usage) { u.Visits = true })
	}
	if r.store == nil {
		return out, nil
	}
	users, err := r.store.UserSettingsByKey(
		backup.KeyEnabled, backup.KeySource, backup.KeySystemID, backup.KeyBucket,
		"image_upload.provider", "image_upload.s3.source", "image_upload.s3.system_id",
	)
	if err != nil {
		return nil, err
	}
	for _, values := range users {
		if settingBool(values, backup.KeyEnabled) {
			source := backup.NormalizeSource(settingString(values, backup.KeySource), backup.S3Config{Bucket: settingString(values, backup.KeyBucket)})
			if source == backup.SourceSystem {
				add(r.s3.ResolveID(settingString(values, backup.KeySystemID), systems3.UseBackups), func(u *systemS3Usage) { u.BackupUsers++ })
			}
		}
		if strings.EqualFold(settingString(values, "image_upload.provider"), "s3") && settingString(values, "image_upload.s3.source") == store.ImageS3SourceSystem {
			add(r.s3.ResolveID(settingString(values, "image_upload.s3.system_id"), systems3.UseImages), func(u *systemS3Usage) { u.ImageUsers++ })
		}
	}
	for _, e := range r.s3.List() {
		files, owners, err := r.store.CountSystemS3Media(e.ID)
		if err != nil {
			return nil, err
		}
		if files > 0 {
			add(e.ID, func(u *systemS3Usage) { u.ImageFiles, u.ImageOwners = files, owners })
		}
	}
	return out, nil
}

func (r *adminS3Routes) entry(e systems3.Entry, usage systemS3Usage) systemS3Entry {
	out := systemS3Entry{
		Entry:      e,
		SecretSet:  e.S3.Secret != "",
		Configured: e.Configured(),
		Paths: map[string]string{
			"audit":        e.Prefix(systems3.FolderAudit) + "/",
			"visits":       e.Prefix(systems3.FolderVisits) + "/",
			"user_backups": e.Prefix(systems3.FolderUserBackups) + "/<user-id>/",
			"images":       e.Prefix(systems3.FolderImages) + "/<user-id>/",
		},
		Usage: usage,
	}
	// The secret never leaves the server.
	out.S3.Secret = ""
	return out
}

func (r *adminS3Routes) list(c echo.Context) error {
	usage, err := r.usage()
	if err != nil {
		return serverError("Failed to work out system S3 usage", err)
	}
	resp := systemS3ListResponse{Services: []systemS3Entry{}, MaxServices: systems3.MaxServices}
	for _, e := range r.s3.List() {
		resp.Services = append(resp.Services, r.entry(e, usage[e.ID]))
	}
	return c.JSON(http.StatusOK, resp)
}

func useNames(uses []string) string {
	names := map[string]string{systems3.UseImages: "images", systems3.UseBackups: "backups", systems3.UseLogs: "log archives"}
	parts := make([]string, 0, len(uses))
	for _, u := range uses {
		parts = append(parts, names[u])
	}
	return strings.Join(parts, ", ")
}

func (r *adminS3Routes) probe(c echo.Context, id string, next systems3.Entry) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), adminS3Timeout)
	defer cancel()
	return r.s3.Test(ctx, id, next)
}

func (r *adminS3Routes) create(c echo.Context) error {
	var body systems3.Entry
	if err := c.Bind(&body); err != nil {
		return badRequest("Invalid request body", err)
	}
	prepared, err := r.s3.Prepared("", body)
	if err != nil {
		return badRequest(err.Error(), nil)
	}
	// Prove the connection works before anything is offered on it.
	if err := r.probe(c, "", prepared); err != nil {
		return badRequest("S3 check failed: "+err.Error(), nil)
	}
	created, err := r.s3.Create(body)
	if err != nil {
		return badRequest(err.Error(), nil)
	}
	recordAudit(c, audit.ActionAdminS3, created.ID, map[string]any{
		"op":       "create",
		"name":     created.Name,
		"bucket":   created.S3.Bucket,
		"endpoint": created.S3.Endpoint,
		"prefix":   created.S3.Prefix,
		"uses":     created.Uses.List(),
	})
	return c.JSON(http.StatusOK, r.entry(created, systemS3Usage{}))
}

func (r *adminS3Routes) update(c echo.Context) error {
	id := c.PathParam("id")
	previous, ok := r.s3.Get(id)
	if !ok || previous.ID != id {
		return notFound("System S3 service not found")
	}
	var body systems3.Entry
	if err := c.Bind(&body); err != nil {
		return badRequest("Invalid request body", err)
	}
	prepared, err := r.s3.Prepared(id, body)
	if err != nil {
		return badRequest(err.Error(), nil)
	}
	usageByID, err := r.usage()
	if err != nil {
		return serverError("Failed to work out system S3 usage", err)
	}
	usage := usageByID[id]
	// Whatever writes here now would start failing: switch it away first.
	blocked := []string{}
	for _, use := range previous.Uses.List() {
		if !prepared.Uses.Has(use) && usage.blocks(use) {
			blocked = append(blocked, use)
		}
	}
	if len(blocked) > 0 {
		return badRequest("This storage is still used for "+useNames(blocked)+"; switch those to another storage before turning the use off", nil)
	}
	// Prove a changed connection works before anything writes to it.
	if prepared.S3 != previous.S3 {
		if err := r.probe(c, id, prepared); err != nil {
			return badRequest("S3 check failed: "+err.Error(), nil)
		}
	}
	next, err := r.s3.Update(id, body)
	if err != nil {
		return badRequest(err.Error(), nil)
	}
	recordAudit(c, audit.ActionAdminS3, id, map[string]any{
		"op":             "update",
		"name":           [2]string{previous.Name, next.Name},
		"bucket":         [2]string{previous.S3.Bucket, next.S3.Bucket},
		"endpoint":       [2]string{previous.S3.Endpoint, next.S3.Endpoint},
		"prefix":         [2]string{previous.S3.Prefix, next.S3.Prefix},
		"uses":           [2][]string{previous.Uses.List(), next.Uses.List()},
		"secret_changed": body.S3.Secret != "",
	})
	return c.JSON(http.StatusOK, r.entry(next, usage))
}

func (r *adminS3Routes) remove(c echo.Context) error {
	id := c.PathParam("id")
	previous, ok := r.s3.Get(id)
	if !ok || previous.ID != id {
		return notFound("System S3 service not found")
	}
	usageByID, err := r.usage()
	if err != nil {
		return serverError("Failed to work out system S3 usage", err)
	}
	if usageByID[id].inUse() {
		return badRequest("This storage is still in use (see its usage); switch everything using it to another storage first. Images already stored on it keep it in use.", nil)
	}
	if err := r.s3.Delete(id); err != nil {
		if errors.Is(err, systems3.ErrNotFound) {
			return notFound("System S3 service not found")
		}
		return serverError("Failed to delete the system S3 service", err)
	}
	recordAudit(c, audit.ActionAdminS3, id, map[string]any{"op": "delete", "name": previous.Name, "bucket": previous.S3.Bucket})
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// test checks a connection being entered; with id, an empty secret means
// that service's stored one.
func (r *adminS3Routes) test(c echo.Context) error {
	var body struct {
		systems3.Entry
	}
	if err := c.Bind(&body); err != nil {
		return badRequest("Invalid request body", err)
	}
	if err := r.probe(c, strings.TrimSpace(body.ID), body.Entry); err != nil {
		return badRequest("Connection test failed: "+err.Error(), nil)
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// testSaved checks a saved service as it is.
func (r *adminS3Routes) testSaved(c echo.Context) error {
	id := c.PathParam("id")
	e, ok := r.s3.Get(id)
	if !ok || e.ID != id {
		return notFound("System S3 service not found")
	}
	if err := r.probe(c, id, e); err != nil {
		return badRequest("Connection test failed: "+err.Error(), nil)
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}
