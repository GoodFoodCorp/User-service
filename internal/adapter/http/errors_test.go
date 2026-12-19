package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"goodfood/user-service/internal/application"
	"goodfood/user-service/internal/domain"
)

var errDown = errors.New("storage down")

// down implements every port and fails every call, like an unreachable database.
type down struct{}

func (down) GetByUserID(context.Context, string) (*domain.Profile, error) { return nil, errDown }
func (down) Create(context.Context, *domain.Profile) error                { return errDown }
func (down) Update(context.Context, *domain.Profile) error                { return errDown }
func (down) Exists(context.Context, string) (bool, error)                 { return false, errDown }
func (down) GetSettings(context.Context, string) (*domain.UserSettings, error) {
	return nil, errDown
}
func (down) UpdateSettings(context.Context, string, domain.SettingsInput) (*domain.UserSettings, error) {
	return nil, errDown
}

type downAddresses struct{}

func (downAddresses) ListByUser(context.Context, string) ([]domain.Address, error) {
	return nil, errDown
}
func (downAddresses) GetByID(context.Context, string) (*domain.Address, error) { return nil, errDown }
func (downAddresses) Create(context.Context, *domain.Address) error            { return errDown }
func (downAddresses) Delete(context.Context, string) error                     { return errDown }
func (downAddresses) ClearDefault(context.Context, string) error               { return errDown }

type downFavorites struct{}

func (downFavorites) ListByUser(context.Context, string) ([]domain.Favorite, error) {
	return nil, errDown
}
func (downFavorites) Exists(context.Context, string, domain.FavoriteKind, string) (bool, error) {
	return false, errDown
}
func (downFavorites) Create(context.Context, *domain.Favorite) error { return errDown }
func (downFavorites) Delete(context.Context, string, domain.FavoriteKind, string) error {
	return errDown
}

type downNotifications struct{}

func (downNotifications) GetByUserID(context.Context, string) (*domain.NotificationPreferences, error) {
	return nil, errDown
}
func (downNotifications) Upsert(context.Context, *domain.NotificationPreferences) error {
	return errDown
}

type downAvatars struct{}

func (downAvatars) Put(context.Context, string, string, io.Reader, int64) (string, error) {
	return "", errDown
}
func (downAvatars) Delete(context.Context, string) error { return errDown }

type downEraser struct{}

func (downEraser) EraseUser(context.Context, string) error { return errDown }

func downRouter(dbCheck func(context.Context) error) http.Handler {
	uc := application.NewUseCases(application.Deps{
		Profiles: down{}, Addresses: downAddresses{}, Favorites: downFavorites{},
		Notifications: downNotifications{}, Avatars: downAvatars{}, Eraser: downEraser{},
	})
	return NewRouter(NewUserHandler(uc), RouterConfig{
		JWT: testJWT, ServiceAPIKey: apiKey, Log: zerolog.Nop(), DBCheck: dbCheck,
	})
}

func TestStorageFailuresAreReportedAs500WithoutLeakingDetails(t *testing.T) {
	h := downRouter(func(context.Context) error { return nil })
	me := as(t, "u1")

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/users/me", nil},
		{"PUT", "/api/users/me", map[string]any{"first_name": "A"}},
		{"DELETE", "/api/users/me", nil},
		{"GET", "/api/users/me/export", nil},
		{"GET", "/api/users/me/addresses", nil},
		{"POST", "/api/users/me/addresses", map[string]any{"label": "H", "street": "1 rue X", "zip_code": "75001", "city": "Paris", "country_code": "FR"}},
		{"DELETE", "/api/users/me/addresses/a1", nil},
		{"GET", "/api/users/me/settings", nil},
		{"PATCH", "/api/users/me/settings", map[string]any{"dark_mode": true}},
		{"GET", "/api/users/me/favorites", nil},
		{"POST", "/api/users/me/favorites", map[string]any{"kind": "dish", "target_id": "d1"}},
		{"DELETE", "/api/users/me/favorites/dish/d1", nil},
		{"GET", "/api/users/me/notifications", nil},
		{"PUT", "/api/users/me/notifications", map[string]any{"email_orders": true}},
	} {
		rec, body := call(t, h, tc.method, tc.path, me, tc.body)
		assert.Equal(t, 500, rec.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "internal server error", body["error"], "%s %s", tc.method, tc.path)
		assert.NotContains(t, rec.Body.String(), errDown.Error())
	}

	rec := upload(t, h, me, "avatar", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...))
	assert.Equal(t, 500, rec.Code)
}

func TestInternalRoutesReportStorageFailures(t *testing.T) {
	h := downRouter(func(context.Context) error { return nil })
	key := map[string]string{ServiceKeyHeader: apiKey}
	rec, _ := call(t, h, "POST", "/internal/profiles", key, map[string]string{"user_id": "u1"})
	assert.Equal(t, 500, rec.Code)
	rec, _ = call(t, h, "DELETE", "/internal/profiles/u1", key, nil)
	assert.Equal(t, 500, rec.Code)
}

func TestMalformedBodiesAreRejectedWith400(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")
	for _, tc := range [][2]string{
		{"PUT", "/api/users/me"},
		{"POST", "/api/users/me/addresses"},
		{"PATCH", "/api/users/me/settings"},
		{"POST", "/api/users/me/favorites"},
		{"PUT", "/api/users/me/notifications"},
	} {
		rec, body := call(t, h, tc[0], tc[1], me, "{not json")
		assert.Equal(t, 400, rec.Code, "%s %s", tc[0], tc[1])
		assert.Equal(t, "invalid JSON body", body["error"])
	}
}

func TestSettingsAreUnavailableWhenTheRepositoryHasNone(t *testing.T) {
	s := newStore()
	uc := application.NewUseCases(application.Deps{Profiles: profilesOnly{s}})
	h := NewRouter(NewUserHandler(uc), RouterConfig{JWT: testJWT, ServiceAPIKey: apiKey, Log: zerolog.Nop(),
		DBCheck: func(context.Context) error { return nil }})
	rec, _ := call(t, h, "GET", "/api/users/me/settings", as(t, "u1"), nil)
	assert.Equal(t, 400, rec.Code)
}

// profilesOnly hides the settings methods of the store.
type profilesOnly struct{ s *store }

func (p profilesOnly) GetByUserID(ctx context.Context, id string) (*domain.Profile, error) {
	return p.s.GetByUserID(ctx, id)
}
func (p profilesOnly) Create(ctx context.Context, pr *domain.Profile) error {
	return p.s.Create(ctx, pr)
}
func (p profilesOnly) Update(ctx context.Context, pr *domain.Profile) error {
	return p.s.Update(ctx, pr)
}
func (p profilesOnly) Exists(ctx context.Context, id string) (bool, error) {
	return p.s.Exists(ctx, id)
}

func TestReadyzReportsDatabaseState(t *testing.T) {
	ok, _ := call(t, downRouter(func(context.Context) error { return nil }), "GET", "/readyz", nil, nil)
	assert.Equal(t, 200, ok.Code)
	ko, body := call(t, downRouter(func(context.Context) error { return errDown }), "GET", "/readyz", nil, nil)
	assert.Equal(t, 503, ko.Code)
	assert.Equal(t, "db unavailable", body["status"])
}

func TestAuthAcceptsTheCookieAndRejectsBadTokens(t *testing.T) {
	h := newRouter(newStore())
	token := signTestToken(t, map[string]any{"sub": "u1", "role_slugs": []string{"USER"}})

	req := httptest.NewRequest("GET", "/api/users/me", nil)
	req.AddCookie(&http.Cookie{Name: "auth_token", Value: token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, 200, rec.Code, "cookie token")

	bad, _ := call(t, h, "GET", "/api/users/me", map[string]string{"Authorization": "Bearer not-a-jwt"}, nil)
	assert.Equal(t, 401, bad.Code)

	noSub := signTestToken(t, map[string]any{"sub": "", "role_slugs": []string{"USER"}})
	rec2, body := call(t, h, "GET", "/api/users/me", map[string]string{"Authorization": "Bearer " + noSub}, nil)
	assert.Equal(t, 401, rec2.Code)
	assert.Equal(t, "token has no subject", body["error"])
}

func TestRequestIDIsGeneratedAndEchoed(t *testing.T) {
	h := newRouter(newStore())
	rec, _ := call(t, h, "GET", "/healthz", nil, nil)
	generated := rec.Header().Get("X-Request-ID")
	require.NotEmpty(t, generated)

	rec, _ = call(t, h, "GET", "/healthz", map[string]string{"X-Request-ID": "abc-123"}, nil)
	assert.Equal(t, "abc-123", rec.Header().Get("X-Request-ID"))
}

func TestLocalAvatarsAreServedWhenConfigured(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(dir+"/a.png", []byte("img"), 0o600))
	uc := application.NewUseCases(application.Deps{Profiles: newStore()})
	h := NewRouter(NewUserHandler(uc), RouterConfig{JWT: testJWT, ServiceAPIKey: apiKey, Log: zerolog.Nop(),
		DBCheck: func(context.Context) error { return nil }, LocalAvatarsDir: dir})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/users/avatars/a.png", nil))
	assert.Equal(t, 200, rec.Code)
	assert.Equal(t, "img", rec.Body.String())
}
