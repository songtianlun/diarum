package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/backup"
	"github.com/songtianlun/diarum/internal/config"
	"github.com/songtianlun/diarum/internal/store"
	"github.com/songtianlun/diarum/internal/systems3"
)

type imageUploadLocalSettings struct {
	Path string `json:"path"`
}

type imageUploadS3Settings struct {
	// Source is "custom" (the connection below) or "system" (the
	// admin-managed system S3 service SystemID). The custom connection is
	// kept while a system service is chosen: images uploaded before still
	// live there.
	Source         string `json:"source"`
	SystemID       string `json:"system_id"`
	Bucket         string `json:"bucket"`
	Region         string `json:"region"`
	Endpoint       string `json:"endpoint"`
	AccessKey      string `json:"access_key"`
	Secret         string `json:"secret"`
	ForcePathStyle bool   `json:"force_path_style"`
	// Prefix is the bucket folder images go to; "" is the bucket root.
	Prefix string `json:"prefix"`
	// PublicURL, when set, serves images straight from the bucket (a CDN or
	// custom domain for its root) instead of through Diarum.
	PublicURL string `json:"public_url"`
}

type imageUploadCheveretoSettings struct {
	Domain  string `json:"domain"`
	APIKey  string `json:"api_key"`
	AlbumID string `json:"album_id"`
}

type imageUploadSettingsResponse struct {
	Provider  string                       `json:"provider"`
	Local     imageUploadLocalSettings     `json:"local"`
	S3        imageUploadS3Settings        `json:"s3"`
	Chevereto imageUploadCheveretoSettings `json:"chevereto"`
	// SystemOptions are the system S3 services offered for images, with
	// the folder this user's images go to on each. Response only.
	SystemOptions []systems3.Option `json:"system_s3_options"`
}

// SystemImageS3 adapts the system S3 services to store.Store.SystemImageS3:
// a user's images go to <global prefix>/images/<user id>/ on a service.
// Uploads need a service offered for images; images already stored on a
// service stay reachable after that use is switched off.
func SystemImageS3(sys *systems3.Service) func(id, owner string, upload bool) (*store.LegacyS3Config, string, bool) {
	return func(id, owner string, upload bool) (*store.LegacyS3Config, string, bool) {
		id = sys.ResolveID(id, systems3.UseImages)
		if upload {
			if _, ok := sys.For(id, systems3.UseImages, systems3.FolderImages); !ok {
				return nil, "", false
			}
		}
		e, _, ok := sys.Locate(id, systems3.FolderImages)
		if !ok {
			return nil, "", false
		}
		return &store.LegacyS3Config{
			Enabled:        true,
			Bucket:         e.S3.Bucket,
			Region:         e.S3.Region,
			Endpoint:       e.S3.Endpoint,
			AccessKey:      e.S3.AccessKey,
			Secret:         e.S3.Secret,
			ForcePathStyle: e.S3.ForcePathStyle,
			Prefix:         systemImagePrefix(e.Prefix(systems3.FolderImages), owner),
			PublicURL:      e.PublicURL,
		}, e.ID, true
	}
}

func systemImagePrefix(prefix, owner string) string {
	return backup.JoinPrefix(prefix, owner)
}

func RegisterImageUploadRoutes(e *echo.Echo, s *store.Store, authMiddleware echo.MiddlewareFunc, sys *systems3.Service) {
	configService := config.NewConfigService(s)
	group := e.Group("/api/v1/image-upload", authMiddleware)

	group.GET("/settings", func(c echo.Context) error {
		userID := auth.CurrentUser(c).ID
		settings, err := loadImageUploadSettings(configService, s, sys, userID)
		if err != nil {
			return serverError("Failed to load image upload settings", err)
		}
		return c.JSON(http.StatusOK, settings)
	})

	group.PUT("/settings", func(c echo.Context) error {
		userID := auth.CurrentUser(c).ID
		var body imageUploadSettingsResponse
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}

		settings, err := normalizeImageUploadSettings(body, s, sys)
		if err != nil {
			var httpErr *echo.HTTPError
			if errors.As(err, &httpErr) {
				return httpErr
			}
			return badRequest("Invalid image upload settings", err)
		}

		payload := map[string]any{
			"image_upload.provider":            settings.Provider,
			"image_upload.local.path":          settings.Local.Path,
			"image_upload.s3.source":           settings.S3.Source,
			"image_upload.s3.system_id":        settings.S3.SystemID,
			"image_upload.s3.bucket":           settings.S3.Bucket,
			"image_upload.s3.region":           settings.S3.Region,
			"image_upload.s3.endpoint":         settings.S3.Endpoint,
			"image_upload.s3.access_key":       settings.S3.AccessKey,
			"image_upload.s3.secret":           settings.S3.Secret,
			"image_upload.s3.force_path_style": settings.S3.ForcePathStyle,
			"image_upload.s3.prefix":           settings.S3.Prefix,
			"image_upload.s3.public_url":       settings.S3.PublicURL,
			"chevereto.enabled":                settings.Provider == "chevereto",
			"chevereto.domain":                 settings.Chevereto.Domain,
			"chevereto.api_key":                settings.Chevereto.APIKey,
			"chevereto.album_id":               settings.Chevereto.AlbumID,
		}
		if err := configService.SetBatch(userID, payload); err != nil {
			return badRequest("Failed to save image upload settings", err)
		}
		recordAudit(c, audit.ActionSettingsUpdate, "image_upload", map[string]any{"keys": settingKeys(payload), "provider": settings.Provider, "s3_source": settings.S3.Source, "s3_system_id": settings.S3.SystemID})

		updated, err := loadImageUploadSettings(configService, s, sys, userID)
		if err != nil {
			return serverError("Failed to reload image upload settings", err)
		}
		return c.JSON(http.StatusOK, map[string]any{"success": true, "settings": updated})
	})

	// How entries show images: which size loads first (quality) and how live
	// photos play by default (live_mode). It only affects display: the stored
	// content always references the original.
	group.GET("/display", func(c echo.Context) error {
		userID := auth.CurrentUser(c).ID
		quality, err := configService.GetString(userID, "image_upload.display_quality")
		if err != nil {
			return serverError("Failed to load image display settings", err)
		}
		if quality = normalizeDisplayQuality(quality); quality == "" {
			quality = "md"
		}
		liveMode, err := configService.GetString(userID, "image_upload.live_mode")
		if err != nil {
			return serverError("Failed to load image display settings", err)
		}
		if liveMode = normalizeLiveMode(liveMode); liveMode == "" {
			liveMode = "loop"
		}
		return c.JSON(http.StatusOK, map[string]any{"quality": quality, "live_mode": liveMode})
	})

	// Either setting may be sent alone; the other one is kept.
	group.PUT("/display", func(c echo.Context) error {
		var body struct {
			Quality  *string `json:"quality"`
			LiveMode *string `json:"live_mode"`
		}
		if err := c.Bind(&body); err != nil {
			return badRequest("Invalid request body", err)
		}
		if body.Quality == nil && body.LiveMode == nil {
			return badRequest("Nothing to update: send quality or live_mode", nil)
		}
		payload := map[string]any{}
		response := map[string]any{"success": true}
		if body.Quality != nil {
			quality := normalizeDisplayQuality(*body.Quality)
			if quality == "" {
				return badRequest("Quality must be one of th, md, original", nil)
			}
			payload["image_upload.display_quality"] = quality
			response["quality"] = quality
		}
		if body.LiveMode != nil {
			liveMode := normalizeLiveMode(*body.LiveMode)
			if liveMode == "" {
				return badRequest("Live mode must be one of loop, once, off", nil)
			}
			payload["image_upload.live_mode"] = liveMode
			response["live_mode"] = liveMode
		}
		if err := configService.SetBatch(auth.CurrentUser(c).ID, payload); err != nil {
			return badRequest("Failed to save image display settings", err)
		}
		detail := map[string]any{"keys": settingKeys(payload)}
		if quality, ok := response["quality"]; ok {
			detail["display_quality"] = quality
		}
		if liveMode, ok := response["live_mode"]; ok {
			detail["live_mode"] = liveMode
		}
		recordAudit(c, audit.ActionSettingsUpdate, "image_upload", detail)
		return c.JSON(http.StatusOK, response)
	})
}

// normalizeLiveMode maps a live photo playback mode to loop, once or off;
// "" when it is none of them.
func normalizeLiveMode(mode string) string {
	switch m := strings.ToLower(strings.TrimSpace(mode)); m {
	case "loop", "once", "off":
		return m
	default:
		return ""
	}
}

// normalizeDisplayQuality maps a requested image display quality to th
// (thumbnail), md (medium) or original; "" when it is none of them.
func normalizeDisplayQuality(quality string) string {
	switch q := strings.ToLower(strings.TrimSpace(quality)); q {
	case "th", "md", "original":
		return q
	default:
		return ""
	}
}

func loadImageUploadSettings(configService *config.ConfigService, s *store.Store, sys *systems3.Service, userID string) (*imageUploadSettingsResponse, error) {
	provider, err := configService.GetString(userID, "image_upload.provider")
	if err != nil {
		return nil, err
	}
	provider = normalizeImageUploadProvider(provider)
	if provider == "" {
		provider = "local"
	}

	localPath, err := configService.GetString(userID, "image_upload.local.path")
	if err != nil {
		return nil, err
	}
	bucket, err := configService.GetString(userID, "image_upload.s3.bucket")
	if err != nil {
		return nil, err
	}
	region, err := configService.GetString(userID, "image_upload.s3.region")
	if err != nil {
		return nil, err
	}
	endpoint, err := configService.GetString(userID, "image_upload.s3.endpoint")
	if err != nil {
		return nil, err
	}
	accessKey, err := configService.GetString(userID, "image_upload.s3.access_key")
	if err != nil {
		return nil, err
	}
	secret, err := configService.GetString(userID, "image_upload.s3.secret")
	if err != nil {
		return nil, err
	}
	forcePathStyle, err := configService.GetBool(userID, "image_upload.s3.force_path_style")
	if err != nil {
		return nil, err
	}
	prefix, err := configService.GetString(userID, "image_upload.s3.prefix")
	if err != nil {
		return nil, err
	}
	publicURL, err := configService.GetString(userID, "image_upload.s3.public_url")
	if err != nil {
		return nil, err
	}
	source, err := configService.GetString(userID, "image_upload.s3.source")
	if err != nil {
		return nil, err
	}
	systemID, err := configService.GetString(userID, "image_upload.s3.system_id")
	if err != nil {
		return nil, err
	}
	source = normalizeImageS3Source(source)
	if source == store.ImageS3SourceSystem {
		systemID = sys.ResolveID(systemID, systems3.UseImages)
	} else {
		systemID = strings.TrimSpace(systemID)
	}
	domain, err := configService.GetString(userID, "chevereto.domain")
	if err != nil {
		return nil, err
	}
	apiKey, err := configService.GetString(userID, "chevereto.api_key")
	if err != nil {
		return nil, err
	}
	albumID, err := configService.GetString(userID, "chevereto.album_id")
	if err != nil {
		return nil, err
	}

	return &imageUploadSettingsResponse{
		Provider: provider,
		Local: imageUploadLocalSettings{
			Path: normalizeLocalPath(s, localPath),
		},
		S3: imageUploadS3Settings{
			Source:         source,
			SystemID:       systemID,
			Bucket:         bucket,
			Region:         region,
			Endpoint:       endpoint,
			AccessKey:      accessKey,
			Secret:         secret,
			ForcePathStyle: forcePathStyle,
			Prefix:         prefix,
			PublicURL:      publicURL,
		},
		Chevereto: imageUploadCheveretoSettings{
			Domain:  strings.TrimRight(strings.TrimSpace(domain), "/"),
			APIKey:  apiKey,
			AlbumID: albumID,
		},
		SystemOptions: sys.Options(systems3.UseImages, systems3.FolderImages, func(prefix string) string {
			return systemImagePrefix(prefix, userID) + "/"
		}),
	}, nil
}

// normalizeImageS3Source maps a stored image S3 source to custom or
// system; settings saved before sources existed are custom.
func normalizeImageS3Source(source string) string {
	if strings.TrimSpace(source) == store.ImageS3SourceSystem {
		return store.ImageS3SourceSystem
	}
	return store.ImageS3SourceCustom
}

func normalizeImageUploadSettings(settings imageUploadSettingsResponse, s *store.Store, sys *systems3.Service) (*imageUploadSettingsResponse, error) {
	settings.SystemOptions = nil
	settings.Provider = normalizeImageUploadProvider(settings.Provider)
	if settings.Provider == "" {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "Provider must be one of local, s3, chevereto")
	}

	settings.Local.Path = normalizeLocalPath(s, settings.Local.Path)
	settings.S3.Bucket = strings.TrimSpace(settings.S3.Bucket)
	settings.S3.Region = strings.TrimSpace(settings.S3.Region)
	settings.S3.Endpoint = strings.TrimSpace(settings.S3.Endpoint)
	settings.S3.AccessKey = strings.TrimSpace(settings.S3.AccessKey)
	settings.S3.Secret = strings.TrimSpace(settings.S3.Secret)
	prefix, err := store.NormalizeS3Prefix(settings.S3.Prefix)
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "S3 "+err.Error())
	}
	settings.S3.Prefix = prefix
	publicURL, err := store.NormalizeS3PublicURL(settings.S3.PublicURL)
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "S3 "+err.Error())
	}
	settings.S3.PublicURL = publicURL
	settings.Chevereto.Domain = strings.TrimRight(strings.TrimSpace(settings.Chevereto.Domain), "/")
	settings.Chevereto.APIKey = strings.TrimSpace(settings.Chevereto.APIKey)
	settings.Chevereto.AlbumID = strings.TrimSpace(settings.Chevereto.AlbumID)

	switch strings.TrimSpace(settings.S3.Source) {
	case "", store.ImageS3SourceCustom:
		settings.S3.Source = store.ImageS3SourceCustom
	case store.ImageS3SourceSystem:
		settings.S3.SystemID = sys.ResolveID(settings.S3.SystemID, systems3.UseImages)
	default:
		return nil, echo.NewHTTPError(http.StatusBadRequest, "S3 source must be custom or system")
	}
	settings.S3.SystemID = strings.TrimSpace(settings.S3.SystemID)
	if settings.Provider == "s3" {
		if settings.S3.Source == store.ImageS3SourceSystem {
			if _, ok := sys.For(settings.S3.SystemID, systems3.UseImages, systems3.FolderImages); !ok {
				return nil, echo.NewHTTPError(http.StatusBadRequest, "The chosen system S3 storage is not available for images")
			}
		} else if err := requireS3Fields(settings.S3.Bucket, settings.S3.Region, settings.S3.AccessKey, settings.S3.Secret); err != nil {
			return nil, err
		}
	}
	if settings.Provider == "chevereto" {
		if settings.Chevereto.Domain == "" || settings.Chevereto.APIKey == "" {
			return nil, echo.NewHTTPError(http.StatusBadRequest, "Domain and API Key are required for Chevereto")
		}
	}

	return &settings, nil
}

// requireS3Fields is the S3 check shared by image uploads and backups.
func requireS3Fields(bucket, region, accessKey, secret string) error {
	if bucket == "" || region == "" || accessKey == "" || secret == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "Bucket, region, access key and secret are required for S3")
	}
	return nil
}

func normalizeImageUploadProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "local", "s3", "chevereto":
		return strings.ToLower(strings.TrimSpace(provider))
	default:
		return ""
	}
}

func normalizeLocalPath(s *store.Store, path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return s.DefaultLocalMediaDir()
	}
	return trimmed
}
