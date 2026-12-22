package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"goodfood/user-service/internal/application"
	"goodfood/user-service/internal/domain"
)

// store is an in-memory implementation of every port: real use cases and rules, no database.
type store struct {
	mu            sync.Mutex
	profiles      map[string]*domain.Profile
	addresses     map[string]*domain.Address
	favorites     map[string]*domain.Favorite
	notifications map[string]*domain.NotificationPreferences
	settings      map[string]*domain.UserSettings
	objects       map[string]bool
	erased        []string
}

func newStore() *store {
	return &store{
		profiles: map[string]*domain.Profile{}, addresses: map[string]*domain.Address{}, favorites: map[string]*domain.Favorite{},
		notifications: map[string]*domain.NotificationPreferences{}, settings: map[string]*domain.UserSettings{}, objects: map[string]bool{},
	}
}

// profiles
func (s *store) GetByUserID(_ context.Context, id string) (*domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.profiles[id]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, domain.NewNotFoundError("profile not found")
}
func (s *store) Create(_ context.Context, p *domain.Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *p
	s.profiles[p.UserID] = &cp
	return nil
}
func (s *store) Update(_ context.Context, p *domain.Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *p
	s.profiles[p.UserID] = &cp
	return nil
}
func (s *store) Exists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.profiles[id]
	return ok, nil
}
func (s *store) GetSettings(_ context.Context, id string) (*domain.UserSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.settings[id]; ok {
		cp := *v
		return &cp, nil
	}
	return &domain.UserSettings{UserID: id, OrderTracking: true}, nil
}
func (s *store) UpdateSettings(ctx context.Context, id string, in domain.SettingsInput) (*domain.UserSettings, error) {
	cur, _ := s.GetSettings(ctx, id)
	if in.DarkMode != nil {
		cur.DarkMode = *in.DarkMode
	}
	if in.Cutlery != nil {
		cur.Cutlery = *in.Cutlery
	}
	s.mu.Lock()
	s.settings[id] = cur
	s.mu.Unlock()
	return cur, nil
}

// the same store plays each repository through a thin view
type addressRepo struct{ *store }
type favoriteRepo struct{ *store }
type notificationRepo struct{ *store }
type avatarStore struct{ *store }
type eraser struct{ *store }

func (r addressRepo) ListByUser(_ context.Context, id string) ([]domain.Address, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []domain.Address{}
	for _, a := range r.addresses {
		if a.UserID == id {
			out = append(out, *a)
		}
	}
	return out, nil
}
func (r addressRepo) GetByID(_ context.Context, id string) (*domain.Address, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.addresses[id]; ok {
		cp := *a
		return &cp, nil
	}
	return nil, domain.NewNotFoundError("address not found")
}
func (r addressRepo) Create(_ context.Context, a *domain.Address) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *a
	r.addresses[a.ID] = &cp
	return nil
}
func (r addressRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.addresses, id)
	return nil
}
func (r addressRepo) ClearDefault(_ context.Context, user string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.addresses {
		if a.UserID == user {
			a.IsDefault = false
		}
	}
	return nil
}

func favKey(u string, k domain.FavoriteKind, t string) string { return u + "|" + string(k) + "|" + t }
func (r favoriteRepo) ListByUser(_ context.Context, u string) ([]domain.Favorite, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []domain.Favorite{}
	for _, f := range r.favorites {
		if f.UserID == u {
			out = append(out, *f)
		}
	}
	return out, nil
}
func (r favoriteRepo) Exists(_ context.Context, u string, k domain.FavoriteKind, t string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.favorites[favKey(u, k, t)]
	return ok, nil
}
func (r favoriteRepo) Create(_ context.Context, f *domain.Favorite) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.favorites[favKey(f.UserID, f.Kind, f.TargetID)]; ok {
		*f = *old
		return nil
	}
	cp := *f
	r.favorites[favKey(f.UserID, f.Kind, f.TargetID)] = &cp
	return nil
}
func (r favoriteRepo) Delete(_ context.Context, u string, k domain.FavoriteKind, t string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.favorites, favKey(u, k, t))
	return nil
}

func (r notificationRepo) GetByUserID(_ context.Context, u string) (*domain.NotificationPreferences, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.notifications[u]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, domain.NewNotFoundError("notification preferences not found")
}
func (r notificationRepo) Upsert(_ context.Context, p *domain.NotificationPreferences) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *p
	r.notifications[p.UserID] = &cp
	return nil
}

func (r avatarStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) (string, error) {
	_, _ = io.Copy(io.Discard, body)
	r.mu.Lock()
	defer r.mu.Unlock()
	url := "https://cdn.test/" + key
	r.objects[url] = true
	return url, nil
}
func (r avatarStore) Delete(_ context.Context, url string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.objects, url)
	return nil
}

func (r eraser) EraseUser(_ context.Context, u string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.erased = append(r.erased, u)
	delete(r.profiles, u)
	for k, a := range r.addresses {
		if a.UserID == u {
			delete(r.addresses, k)
		}
	}
	for k, f := range r.favorites {
		if f.UserID == u {
			delete(r.favorites, k)
		}
	}
	delete(r.notifications, u)
	return nil
}

const apiKey = "svc-key"

func newRouter(s *store) http.Handler {
	uc := application.NewUseCases(application.Deps{
		Profiles: s, Addresses: addressRepo{s}, Favorites: favoriteRepo{s}, Notifications: notificationRepo{s},
		Avatars: avatarStore{s}, Eraser: eraser{s},
	})
	return NewRouter(NewUserHandler(uc), RouterConfig{
		JWT: testJWT, ServiceAPIKey: apiKey, Log: zerolog.Nop(), DBCheck: func(context.Context) error { return nil },
	})
}

func as(t *testing.T, id string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + signTestToken(t, map[string]any{"sub": id, "role_slugs": []string{"USER"}})}
}

func call(t *testing.T, h http.Handler, method, path string, headers map[string]string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	switch b := body.(type) {
	case nil:
	case string:
		buf.WriteString(b)
	default:
		_ = json.NewEncoder(&buf).Encode(b)
	}
	req := httptest.NewRequest(method, path, &buf)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestEveryUserRouteNeedsAToken(t *testing.T) {
	h := newRouter(newStore())
	for _, r := range [][2]string{
		{"GET", "/api/users/me"}, {"PUT", "/api/users/me"}, {"DELETE", "/api/users/me"}, {"GET", "/api/users/me/export"},
		{"POST", "/api/users/me/avatar"}, {"GET", "/api/users/me/addresses"}, {"POST", "/api/users/me/addresses"},
		{"DELETE", "/api/users/me/addresses/x"}, {"GET", "/api/users/me/settings"}, {"PATCH", "/api/users/me/settings"},
		{"GET", "/api/users/me/favorites"}, {"POST", "/api/users/me/favorites"}, {"DELETE", "/api/users/me/favorites/dish/x"},
		{"GET", "/api/users/me/notifications"}, {"PUT", "/api/users/me/notifications"},
	} {
		if rec, _ := call(t, h, r[0], r[1], nil, nil); rec.Code != 401 {
			t.Errorf("%v without token = %d, want 401", r, rec.Code)
		}
	}
}

func TestHealth(t *testing.T) {
	h := newRouter(newStore())
	if rec, _ := call(t, h, "GET", "/healthz", nil, nil); rec.Code != 200 {
		t.Errorf("healthz = %d", rec.Code)
	}
	if rec, _ := call(t, h, "GET", "/readyz", nil, nil); rec.Code != 200 {
		t.Errorf("readyz = %d", rec.Code)
	}
	down := NewRouter(NewUserHandler(nil), RouterConfig{JWT: testJWT, ServiceAPIKey: apiKey, Log: zerolog.Nop(), DBCheck: func(context.Context) error { return context.DeadlineExceeded }})
	if rec, _ := call(t, down, "GET", "/readyz", nil, nil); rec.Code != 503 {
		t.Errorf("readyz with the database down = %d", rec.Code)
	}
}

func TestProfileIsCreatedOnFirstReadAndValidatedOnUpdate(t *testing.T) {
	s := newStore()
	h := newRouter(s)
	me := as(t, "u1")

	rec, out := call(t, h, "GET", "/api/users/me", me, nil)
	if rec.Code != 200 || out["user_id"] != "u1" {
		t.Fatalf("first read = %d %v", rec.Code, out)
	}
	if _, ok := s.profiles["u1"]; !ok {
		t.Error("the profile was not stored")
	}

	rec, out = call(t, h, "PUT", "/api/users/me", me, map[string]any{"first_name": " Marie ", "last_name": "Dupont", "phone": "0601020304", "age": 34})
	if rec.Code != 200 || out["first_name"] != "Marie" || out["age"].(float64) != 34 {
		t.Errorf("update = %d %v", rec.Code, out)
	}
	if rec, _ := call(t, h, "PUT", "/api/users/me", me, map[string]any{"age": 300}); rec.Code != 400 {
		t.Errorf("age 300 = %d, want 400", rec.Code)
	}
	if rec, _ := call(t, h, "PUT", "/api/users/me", me, "{nope"); rec.Code != 400 {
		t.Errorf("bad JSON = %d, want 400", rec.Code)
	}
	if _, again := call(t, h, "GET", "/api/users/me", me, nil); again["first_name"] != "Marie" {
		t.Errorf("a refused update must not have changed the profile: %v", again)
	}
}

func TestOneUserNeverSeesAnothersData(t *testing.T) {
	h := newRouter(newStore())
	alice, bob := as(t, "alice"), as(t, "bob")

	rec, addr := call(t, h, "POST", "/api/users/me/addresses", alice, map[string]any{"street": "10 rue de Rivoli", "zip_code": "75001", "city": "Paris"})
	if rec.Code != 201 || addr["full_address"] != "10 rue de Rivoli, 75001 Paris, France" || addr["label"] != "Domicile" {
		t.Fatalf("add address = %d %v", rec.Code, addr)
	}
	call(t, h, "POST", "/api/users/me/favorites", alice, map[string]any{"kind": "dish", "target_id": "d1"})

	if rec, _ := call(t, h, "GET", "/api/users/me/addresses", bob, nil); strings.Contains(rec.Body.String(), "Rivoli") {
		t.Error("bob can read alice's address")
	}
	if rec, _ := call(t, h, "GET", "/api/users/me/favorites", bob, nil); strings.Contains(rec.Body.String(), "d1") {
		t.Error("bob can read alice's favorites")
	}
	if rec, _ := call(t, h, "DELETE", "/api/users/me/addresses/"+addr["id"].(string), bob, nil); rec.Code != 403 {
		t.Errorf("bob deleting alice's address = %d, want 403", rec.Code)
	}
	if rec, _ := call(t, h, "GET", "/api/users/me/addresses", alice, nil); !strings.Contains(rec.Body.String(), "Rivoli") {
		t.Error("the refused deletion removed alice's address")
	}
	if rec, _ := call(t, h, "DELETE", "/api/users/me/addresses/"+addr["id"].(string), alice, nil); rec.Code != 204 {
		t.Errorf("alice deleting her address = %d, want 204", rec.Code)
	}
	if rec, _ := call(t, h, "DELETE", "/api/users/me/addresses/unknown", alice, nil); rec.Code != 404 {
		t.Errorf("unknown address = %d, want 404", rec.Code)
	}
}

func TestAddresses(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")

	if rec, _ := call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"street": "x", "city": "y", "country_code": "US"}); rec.Code != 400 {
		t.Errorf("address outside the EU = %d, want 400", rec.Code)
	}
	if rec, _ := call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"city": "y"}); rec.Code != 400 {
		t.Errorf("address without a street = %d, want 400", rec.Code)
	}
	if rec, _ := call(t, h, "POST", "/api/users/me/addresses", me, "{nope"); rec.Code != 400 {
		t.Errorf("bad JSON = %d, want 400", rec.Code)
	}

	call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"street": "A", "city": "Paris", "is_default": true})
	call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"street": "B", "city": "Lyon", "is_default": true})
	rec, _ := call(t, h, "GET", "/api/users/me/addresses", me, nil)
	var list []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	defaults := 0
	for _, a := range list {
		if a["is_default"] == true {
			defaults++
		}
	}
	if len(list) != 2 || defaults != 1 {
		t.Errorf("%d addresses with %d default, want 2 with exactly 1", len(list), defaults)
	}
}

func TestFavorites(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")

	if rec, _ := call(t, h, "POST", "/api/users/me/favorites", me, map[string]any{"kind": "chef", "target_id": "x"}); rec.Code != 400 {
		t.Errorf("unknown kind = %d, want 400", rec.Code)
	}
	if rec, _ := call(t, h, "POST", "/api/users/me/favorites", me, map[string]any{"kind": "dish"}); rec.Code != 400 {
		t.Errorf("no target = %d, want 400", rec.Code)
	}
	for i := 0; i < 2; i++ { // adding twice is not an error and does not duplicate
		if rec, _ := call(t, h, "POST", "/api/users/me/favorites", me, map[string]any{"kind": "restaurant", "target_id": "r1"}); rec.Code != 201 {
			t.Fatalf("add #%d = %d", i, rec.Code)
		}
	}
	rec, _ := call(t, h, "GET", "/api/users/me/favorites", me, nil)
	var list []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0]["kind"] != "restaurant" {
		t.Errorf("favorites = %v", list)
	}
	if rec, _ := call(t, h, "DELETE", "/api/users/me/favorites/restaurant/r1", me, nil); rec.Code != 204 {
		t.Errorf("remove = %d, want 204", rec.Code)
	}
	if rec, _ := call(t, h, "GET", "/api/users/me/favorites", me, nil); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("favorites after removal = %s", rec.Body)
	}
}

func TestNotificationPreferencesDefaultToNoMarketing(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")

	_, def := call(t, h, "GET", "/api/users/me/notifications", me, nil)
	if def["email_orders"] != true || def["email_promos"] != false || def["sms_orders"] != false {
		t.Errorf("defaults = %v", def)
	}
	_, saved := call(t, h, "PUT", "/api/users/me/notifications", me, map[string]any{"email_orders": false, "email_promos": true, "sms_orders": true})
	if saved["email_promos"] != true || saved["email_orders"] != false {
		t.Errorf("saved = %v", saved)
	}
	if _, again := call(t, h, "GET", "/api/users/me/notifications", me, nil); again["sms_orders"] != true {
		t.Errorf("not persisted: %v", again)
	}
	if rec, _ := call(t, h, "PUT", "/api/users/me/notifications", me, "{nope"); rec.Code != 400 {
		t.Errorf("bad JSON = %d, want 400", rec.Code)
	}
}

func TestSettingsPatchChangesOnlyWhatIsSent(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")

	_, s := call(t, h, "PATCH", "/api/users/me/settings", me, map[string]any{"dark_mode": true})
	if s["dark_mode"] != true || s["order_tracking"] != true {
		t.Errorf("settings = %v", s)
	}
	_, s = call(t, h, "PATCH", "/api/users/me/settings", me, map[string]any{"cutlery": true})
	if s["dark_mode"] != true || s["cutlery"] != true {
		t.Errorf("a second patch must keep the first: %v", s)
	}
	if rec, _ := call(t, h, "PATCH", "/api/users/me/settings", me, "{nope"); rec.Code != 400 {
		t.Errorf("bad JSON = %d, want 400", rec.Code)
	}
	if rec, _ := call(t, h, "GET", "/api/users/me/settings", me, nil); rec.Code != 200 {
		t.Errorf("GET settings = %d", rec.Code)
	}
}

func upload(t *testing.T, h http.Handler, headers map[string]string, field string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile(field, "a.bin")
	_, _ = part.Write(content)
	_ = w.Close()
	req := httptest.NewRequest("POST", "/api/users/me/avatar", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAvatarUpload(t *testing.T) {
	s := newStore()
	h := newRouter(s)
	me := as(t, "u1")
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)

	rec := upload(t, h, me, "avatar", png)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "https://cdn.test/avatars/u1-") || !strings.Contains(rec.Body.String(), ".png") {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	first := len(s.objects)

	upload(t, h, me, "avatar", png)
	if len(s.objects) != first {
		t.Errorf("%d stored images after a replacement, want %d: the previous avatar must be deleted", len(s.objects), first)
	}

	for name, tc := range map[string]struct {
		field   string
		content []byte
	}{
		"a text file posing as an image": {"avatar", []byte("<script>alert(1)</script>")},
		"an executable":                  {"avatar", append([]byte("MZ"), bytes.Repeat([]byte{0}, 64)...)},
		"an empty file":                  {"avatar", nil},
		"the wrong field name":           {"photo", png},
	} {
		if rec := upload(t, h, me, tc.field, tc.content); rec.Code != 400 {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
	if rec := upload(t, h, me, "avatar", bytes.Repeat([]byte("A"), application.MaxAvatarBytes+100)); rec.Code != 400 {
		t.Errorf("a 5 MB+ file = %d, want 400", rec.Code)
	}
}

func TestExportGathersEverythingHeld(t *testing.T) {
	h := newRouter(newStore())
	me := as(t, "u1")
	call(t, h, "PUT", "/api/users/me", me, map[string]any{"first_name": "Marie"})
	call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"street": "A", "city": "Paris"})
	call(t, h, "POST", "/api/users/me/favorites", me, map[string]any{"kind": "dish", "target_id": "d1"})
	call(t, h, "PUT", "/api/users/me/notifications", me, map[string]any{"email_orders": true})

	rec, out := call(t, h, "GET", "/api/users/me/export", me, nil)
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export = %d %v", rec.Code, rec.Header())
	}
	for _, key := range []string{"profile", "addresses", "favorites", "settings", "notification_preferences"} {
		if out[key] == nil {
			t.Errorf("export lacks %q: %v", key, out)
		}
	}
}

func TestErasure(t *testing.T) {
	s := newStore()
	h := newRouter(s)
	me := as(t, "u1")
	call(t, h, "POST", "/api/users/me/addresses", me, map[string]any{"street": "A", "city": "Paris"})
	call(t, h, "POST", "/api/users/me/favorites", me, map[string]any{"kind": "dish", "target_id": "d1"})
	call(t, h, "GET", "/api/users/me", me, nil)

	if rec, _ := call(t, h, "DELETE", "/api/users/me", me, nil); rec.Code != 204 {
		t.Fatalf("erase = %d", rec.Code)
	}
	if len(s.profiles)+len(s.addresses)+len(s.favorites) != 0 {
		t.Errorf("data left behind: %d profiles, %d addresses, %d favorites", len(s.profiles), len(s.addresses), len(s.favorites))
	}
}

func TestInternalRoutes(t *testing.T) {
	s := newStore()
	h := newRouter(s)
	key := map[string]string{"X-Service-Key": apiKey}

	for _, headers := range []map[string]string{nil, {"X-Service-Key": "wrong"}, as(t, "u1")} {
		if rec, _ := call(t, h, "POST", "/internal/profiles", headers, map[string]any{"user_id": "u9"}); rec.Code != 401 {
			t.Errorf("create with %v = %d, want 401", headers, rec.Code)
		}
		if rec, _ := call(t, h, "DELETE", "/internal/profiles/u9", headers, nil); rec.Code != 401 {
			t.Errorf("erase with %v = %d, want 401", headers, rec.Code)
		}
	}

	if rec, _ := call(t, h, "POST", "/internal/profiles", key, map[string]any{"user_id": "u9"}); rec.Code != 201 {
		t.Errorf("create = %d, want 201", rec.Code)
	}
	if rec, _ := call(t, h, "POST", "/internal/profiles", key, map[string]any{"user_id": "u9"}); rec.Code != 201 || len(s.profiles) != 1 {
		t.Errorf("a second create must be harmless: %d, %d profiles", rec.Code, len(s.profiles))
	}
	for _, body := range []any{map[string]any{}, "{nope"} {
		if rec, _ := call(t, h, "POST", "/internal/profiles", key, body); rec.Code != 400 {
			t.Errorf("create with %v = %d, want 400", body, rec.Code)
		}
	}
	if rec, _ := call(t, h, "DELETE", "/internal/profiles/u9", key, nil); rec.Code != 204 || len(s.profiles) != 0 {
		t.Errorf("erase = %d, %d profiles left", rec.Code, len(s.profiles))
	}
}
