//go:build integration

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"goodfood/user-service/internal/domain"
)

func isNotFound(err error) bool {
	var de *domain.Error
	return errors.As(err, &de) && de.Code == domain.ErrCodeNotFound
}

func TestProfileCreateGetUpdateExists(t *testing.T) {
	ctx := context.Background()
	repo := NewProfileRepository(testPool(t))
	userID := uuid.NewString()

	if ok, err := repo.Exists(ctx, userID); err != nil || ok {
		t.Fatalf("Exists before create = %v, %v; want false, nil", ok, err)
	}
	if _, err := repo.GetByUserID(ctx, userID); !isNotFound(err) {
		t.Fatalf("GetByUserID on unknown user: want not found, got %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	p := &domain.Profile{UserID: userID, FirstName: "Ada", LastName: "Lovelace", Phone: "0102030405", CreatedAt: now, UpdatedAt: now}
	if err := repo.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	// Create is idempotent: a second call must keep the first row.
	other := *p
	other.FirstName = "Changed"
	if err := repo.Create(ctx, &other); err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetByUserID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FirstName != "Ada" || got.LastName != "Lovelace" || got.Phone != "0102030405" {
		t.Fatalf("unexpected profile %+v", got)
	}
	if got.Age != nil || got.AvatarURL != "" {
		t.Fatalf("age and avatar must default to empty, got %+v", got)
	}
	if ok, err := repo.Exists(ctx, userID); err != nil || !ok {
		t.Fatalf("Exists after create = %v, %v; want true, nil", ok, err)
	}

	age := 36
	got.FirstName = "Augusta"
	got.AvatarURL = "https://example.test/a.png"
	got.Age = &age
	got.UpdatedAt = now.Add(time.Minute)
	if err := repo.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	updated, err := repo.GetByUserID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.FirstName != "Augusta" || updated.AvatarURL != "https://example.test/a.png" {
		t.Fatalf("update not persisted: %+v", updated)
	}
	if updated.Age == nil || *updated.Age != 36 {
		t.Fatalf("age not persisted: %v", updated.Age)
	}
	if !updated.UpdatedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("updated_at = %v, want %v", updated.UpdatedAt, now.Add(time.Minute))
	}
}

func TestSettingsDefaultsAndPartialUpdate(t *testing.T) {
	ctx := context.Background()
	repo := NewProfileRepository(testPool(t))
	userID := uuid.NewString()

	s, err := repo.GetSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if s.UserID != userID || s.DarkMode || !s.Cutlery || !s.OrderTracking || s.Promos || !s.Newsletter {
		t.Fatalf("unexpected default settings %+v", s)
	}

	dark, noCutlery := true, false
	updated, err := repo.UpdateSettings(ctx, userID, domain.SettingsInput{DarkMode: &dark, Cutlery: &noCutlery})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.DarkMode || updated.Cutlery {
		t.Fatalf("returned settings not updated: %+v", updated)
	}

	again, err := repo.GetSettings(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if !again.DarkMode || again.Cutlery {
		t.Fatalf("update not persisted: %+v", again)
	}
	if !again.OrderTracking || !again.Newsletter || again.Promos {
		t.Fatalf("untouched fields must keep their value: %+v", again)
	}
}

func TestAddressLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewAddressRepository(testPool(t))
	userID, otherUser := uuid.NewString(), uuid.NewString()
	base := time.Now().UTC().Truncate(time.Microsecond)

	mk := func(user, street string, def bool, age time.Duration) *domain.Address {
		return &domain.Address{
			ID: uuid.NewString(), UserID: user, Label: "home", Street: street, ZipCode: "75001",
			City: "Paris", CountryCode: "FR", IsDefault: def, CreatedAt: base.Add(age),
		}
	}
	old := mk(userID, "1 rue Ancienne", false, -time.Hour)
	recent := mk(userID, "2 rue Recente", false, 0)
	def := mk(userID, "3 rue Defaut", true, -2*time.Hour)
	foreign := mk(otherUser, "4 rue Autre", true, 0)
	for _, a := range []*domain.Address{old, recent, def, foreign} {
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	got, err := repo.GetByID(ctx, recent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Street != "2 rue Recente" || got.CountryCode != "FR" || got.UserID != userID || !got.CreatedAt.Equal(recent.CreatedAt) {
		t.Fatalf("unexpected address %+v", got)
	}

	list, err := repo.ListByUser(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, a := range list {
		order = append(order, a.ID)
	}
	want := []string{def.ID, recent.ID, old.ID}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("list order = %v, want default first then newest %v", order, want)
	}

	if err := repo.ClearDefault(ctx, userID); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListByUser(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.IsDefault {
			t.Fatalf("address %s is still default", a.ID)
		}
	}
	if f, err := repo.GetByID(ctx, foreign.ID); err != nil || !f.IsDefault {
		t.Fatalf("another user's default must be kept, got %+v, %v", f, err)
	}

	if err := repo.Delete(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, old.ID); !isNotFound(err) {
		t.Fatalf("GetByID after delete: want not found, got %v", err)
	}
	if err := repo.Delete(ctx, old.ID); !isNotFound(err) {
		t.Fatalf("second Delete: want not found, got %v", err)
	}
	if _, err := repo.GetByID(ctx, uuid.NewString()); !isNotFound(err) {
		t.Fatalf("GetByID unknown: want not found, got %v", err)
	}
}

func TestAddressCountryCodeIsMandatoryTwoLetters(t *testing.T) {
	ctx := context.Background()
	repo := NewAddressRepository(testPool(t))
	a := &domain.Address{ID: uuid.NewString(), UserID: uuid.NewString(), Street: "1 rue A", City: "Paris", CountryCode: "FRA", CreatedAt: time.Now().UTC()}
	if err := repo.Create(ctx, a); err == nil {
		t.Fatal("a 3-letter country code must be rejected by CHAR(2)")
	}
	a.CountryCode = "BE"
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(ctx, a.ID)
	if err != nil || got.CountryCode != "BE" {
		t.Fatalf("got %+v, %v; want country BE", got, err)
	}
	// Primary key: the same id cannot be inserted twice.
	err = repo.Create(ctx, a)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("duplicate id: want unique violation 23505, got %v", err)
	}
}

func TestFavoriteCreateIsIdempotentAndScoped(t *testing.T) {
	ctx := context.Background()
	repo := NewFavoriteRepository(testPool(t))
	userID, otherUser, target := uuid.NewString(), uuid.NewString(), uuid.NewString()

	if ok, err := repo.Exists(ctx, userID, domain.FavoriteKindRestaurant, target); err != nil || ok {
		t.Fatalf("Exists before create = %v, %v; want false, nil", ok, err)
	}
	first, err := domain.NewFavorite(userID, domain.FavoriteKindRestaurant, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, first); err != nil {
		t.Fatal(err)
	}

	// Starring again keeps the original row and its id / created_at.
	second, err := domain.NewFavorite(userID, domain.FavoriteKindRestaurant, target)
	if err != nil {
		t.Fatal(err)
	}
	second.CreatedAt = first.CreatedAt.Add(time.Hour)
	if err := repo.Create(ctx, second); err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("duplicate favorite must return the original row: first=%+v second=%+v", first, second)
	}

	// Same target but another kind, and another user, are distinct favorites.
	dish, _ := domain.NewFavorite(userID, domain.FavoriteKindDish, target)
	foreign, _ := domain.NewFavorite(otherUser, domain.FavoriteKindRestaurant, target)
	for _, f := range []*domain.Favorite{dish, foreign} {
		if err := repo.Create(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListByUser(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("want 2 favorites for the user, got %d", len(list))
	}

	if err := repo.Delete(ctx, userID, domain.FavoriteKindRestaurant, target); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.Exists(ctx, userID, domain.FavoriteKindRestaurant, target); err != nil || ok {
		t.Fatalf("Exists after delete = %v, %v; want false, nil", ok, err)
	}
	if ok, err := repo.Exists(ctx, userID, domain.FavoriteKindDish, target); err != nil || !ok {
		t.Fatalf("the dish favorite must remain, got %v, %v", ok, err)
	}
	if ok, err := repo.Exists(ctx, otherUser, domain.FavoriteKindRestaurant, target); err != nil || !ok {
		t.Fatalf("another user's favorite must remain, got %v, %v", ok, err)
	}
	// Deleting something absent is not an error.
	if err := repo.Delete(ctx, userID, domain.FavoriteKindRestaurant, target); err != nil {
		t.Fatal(err)
	}
}

func TestFavoriteKindCheckConstraint(t *testing.T) {
	ctx := context.Background()
	repo := NewFavoriteRepository(testPool(t))
	f := &domain.Favorite{ID: uuid.NewString(), UserID: uuid.NewString(), Kind: "pizza", TargetID: uuid.NewString(), CreatedAt: time.Now().UTC()}
	err := repo.Create(ctx, f)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("unknown kind: want check violation 23514, got %v", err)
	}
}

func TestNotificationPreferencesUpsert(t *testing.T) {
	ctx := context.Background()
	repo := NewNotificationPreferencesRepository(testPool(t))
	userID := uuid.NewString()

	if _, err := repo.GetByUserID(ctx, userID); !isNotFound(err) {
		t.Fatalf("unknown user: want not found, got %v", err)
	}

	p := &domain.NotificationPreferences{UserID: userID, EmailOrders: true, EmailPromos: true, SmsOrders: false}
	if err := repo.Upsert(ctx, p); err != nil {
		t.Fatal(err)
	}
	if p.UpdatedAt.IsZero() {
		t.Fatal("Upsert must fill updated_at")
	}
	got, err := repo.GetByUserID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.EmailOrders || !got.EmailPromos || got.SmsOrders {
		t.Fatalf("unexpected preferences %+v", got)
	}

	p2 := &domain.NotificationPreferences{UserID: userID, EmailOrders: false, EmailPromos: false, SmsOrders: true}
	if err := repo.Upsert(ctx, p2); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetByUserID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EmailOrders || got.EmailPromos || !got.SmsOrders {
		t.Fatalf("upsert must overwrite: %+v", got)
	}
	if p2.UpdatedAt.Before(p.UpdatedAt) {
		t.Fatalf("updated_at went backwards: %v < %v", p2.UpdatedAt, p.UpdatedAt)
	}
}

func TestNotificationPreferencesPromosOffByDefault(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	userID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO notification_preferences (user_id) VALUES ($1)`, userID); err != nil {
		t.Fatal(err)
	}
	got, err := NewNotificationPreferencesRepository(pool).GetByUserID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EmailPromos || !got.EmailOrders || got.SmsOrders {
		t.Fatalf("column defaults after migration 0005 are wrong: %+v", got)
	}
}
