package application

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"goodfood/user-service/internal/domain"
)

var errBoom = errors.New("boom")

// Fault-injecting wrappers: each embeds a working in-memory fake and fails
// the operations whose error field is set.
type errProfiles struct {
	*fakeProfiles
	getErr, createErr, updateErr, existsErr error
}

func (f *errProfiles) GetByUserID(ctx context.Context, id string) (*domain.Profile, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.fakeProfiles.GetByUserID(ctx, id)
}

func (f *errProfiles) Create(ctx context.Context, p *domain.Profile) error {
	if f.createErr != nil {
		return f.createErr
	}
	return f.fakeProfiles.Create(ctx, p)
}

func (f *errProfiles) Update(ctx context.Context, p *domain.Profile) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	return f.fakeProfiles.Update(ctx, p)
}

func (f *errProfiles) Exists(ctx context.Context, id string) (bool, error) {
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return f.fakeProfiles.Exists(ctx, id)
}

type errAddresses struct {
	*fakeAddresses
	listErr, getErr, createErr, deleteErr, clearErr error
}

func (f *errAddresses) ListByUser(ctx context.Context, id string) ([]domain.Address, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.fakeAddresses.ListByUser(ctx, id)
}

func (f *errAddresses) GetByID(ctx context.Context, id string) (*domain.Address, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.fakeAddresses.GetByID(ctx, id)
}

func (f *errAddresses) Create(ctx context.Context, a *domain.Address) error {
	if f.createErr != nil {
		return f.createErr
	}
	return f.fakeAddresses.Create(ctx, a)
}

func (f *errAddresses) Delete(ctx context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.fakeAddresses.Delete(ctx, id)
}

func (f *errAddresses) ClearDefault(ctx context.Context, id string) error {
	if f.clearErr != nil {
		return f.clearErr
	}
	return f.fakeAddresses.ClearDefault(ctx, id)
}

type errFavorites struct {
	*fakeFavorites
	listErr, createErr, deleteErr error
}

func (f *errFavorites) ListByUser(ctx context.Context, id string) ([]domain.Favorite, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.fakeFavorites.ListByUser(ctx, id)
}

func (f *errFavorites) Create(ctx context.Context, fav *domain.Favorite) error {
	if f.createErr != nil {
		return f.createErr
	}
	return f.fakeFavorites.Create(ctx, fav)
}

func (f *errFavorites) Delete(ctx context.Context, u string, k domain.FavoriteKind, t string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.fakeFavorites.Delete(ctx, u, k, t)
}

type errNotifications struct {
	*fakeNotificationPreferences
	getErr, upsertErr error
}

func (f *errNotifications) GetByUserID(ctx context.Context, id string) (*domain.NotificationPreferences, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.fakeNotificationPreferences.GetByUserID(ctx, id)
}

func (f *errNotifications) Upsert(ctx context.Context, p *domain.NotificationPreferences) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	return f.fakeNotificationPreferences.Upsert(ctx, p)
}

type errAvatars struct {
	*fakeAvatars
	putErr, deleteErr error
}

func (f *errAvatars) Put(ctx context.Context, key, ct string, body io.Reader, size int64) (string, error) {
	if f.putErr != nil {
		return "", f.putErr
	}
	return f.fakeAvatars.Put(ctx, key, ct, body, size)
}

func (f *errAvatars) Delete(ctx context.Context, url string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.fakeAvatars.Delete(ctx, url)
}

type errEraser struct{ err error }

func (f errEraser) EraseUser(context.Context, string) error { return f.err }

// settingsProfiles is a profile repository that also stores settings.
type settingsProfiles struct {
	*fakeProfiles
	err error
}

func (s settingsProfiles) GetSettings(_ context.Context, id string) (*domain.UserSettings, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &domain.UserSettings{UserID: id, OrderTracking: true}, nil
}

func (s settingsProfiles) UpdateSettings(_ context.Context, id string, in domain.SettingsInput) (*domain.UserSettings, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := &domain.UserSettings{UserID: id}
	if in.DarkMode != nil {
		out.DarkMode = *in.DarkMode
	}
	return out, nil
}

type parts struct {
	profiles      *errProfiles
	addresses     *errAddresses
	favorites     *errFavorites
	notifications *errNotifications
	avatars       *errAvatars
}

func newParts() *parts {
	return &parts{
		profiles:      &errProfiles{fakeProfiles: newFakeProfiles()},
		addresses:     &errAddresses{fakeAddresses: newFakeAddresses()},
		favorites:     &errFavorites{fakeFavorites: newFakeFavorites()},
		notifications: &errNotifications{fakeNotificationPreferences: newFakeNotificationPreferences()},
		avatars:       &errAvatars{fakeAvatars: newFakeAvatars()},
	}
}

func (p *parts) useCases(eraser domain.UserDataEraser) *UseCases {
	return NewUseCases(Deps{Profiles: p.profiles, Addresses: p.addresses, Favorites: p.favorites,
		Notifications: p.notifications, Avatars: p.avatars, Eraser: eraser})
}

func bg() context.Context { return context.Background() }

func TestSettingsUnavailableWithoutSupport(t *testing.T) {
	uc := newParts().useCases(&fakeEraser{})
	_, err := uc.GetMySettings(bg(), alice)
	assert.Error(t, err)
	_, err = uc.UpdateMySettings(bg(), alice, domain.SettingsInput{})
	assert.Error(t, err)
}

func TestSettingsDelegateToTheRepository(t *testing.T) {
	yes := true
	uc := NewUseCases(Deps{Profiles: settingsProfiles{fakeProfiles: newFakeProfiles()}})
	got, err := uc.GetMySettings(bg(), alice)
	require.NoError(t, err)
	assert.Equal(t, alice.UserID, got.UserID)
	assert.True(t, got.OrderTracking)

	updated, err := uc.UpdateMySettings(bg(), alice, domain.SettingsInput{DarkMode: &yes})
	require.NoError(t, err)
	assert.True(t, updated.DarkMode)

	failing := NewUseCases(Deps{Profiles: settingsProfiles{fakeProfiles: newFakeProfiles(), err: errBoom}})
	_, err = failing.GetMySettings(bg(), alice)
	assert.ErrorIs(t, err, errBoom)
	_, err = failing.UpdateMySettings(bg(), alice, domain.SettingsInput{})
	assert.ErrorIs(t, err, errBoom)
}

func TestEnsureProfileErrors(t *testing.T) {
	p := newParts()
	p.profiles.existsErr = errBoom
	assert.ErrorIs(t, p.useCases(&fakeEraser{}).EnsureProfile(bg(), "u"), errBoom)

	p = newParts()
	assert.Error(t, p.useCases(&fakeEraser{}).EnsureProfile(bg(), "  "), "blank user id is invalid")

	p = newParts()
	p.profiles.createErr = errBoom
	assert.ErrorIs(t, p.useCases(&fakeEraser{}).EnsureProfile(bg(), "u"), errBoom)
}

func TestGetMyProfileErrors(t *testing.T) {
	p := newParts()
	p.profiles.getErr = errBoom
	_, err := p.useCases(&fakeEraser{}).GetMyProfile(bg(), alice)
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	p.profiles.createErr = errBoom
	_, err = p.useCases(&fakeEraser{}).GetMyProfile(bg(), alice)
	assert.ErrorIs(t, err, errBoom, "lazy creation failure is reported")
}

func TestUpdateMyProfileErrors(t *testing.T) {
	p := newParts()
	p.profiles.getErr = errBoom
	_, err := p.useCases(&fakeEraser{}).UpdateMyProfile(bg(), alice, domain.ProfileInput{})
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	_, err = p.useCases(&fakeEraser{}).UpdateMyProfile(bg(), alice, domain.ProfileInput{Phone: strings.Repeat("1", 31)})
	assert.Error(t, err, "invalid input is rejected")

	p = newParts()
	p.profiles.updateErr = errBoom
	_, err = p.useCases(&fakeEraser{}).UpdateMyProfile(bg(), alice, domain.ProfileInput{FirstName: "A"})
	assert.ErrorIs(t, err, errBoom)
}

func TestAddressErrors(t *testing.T) {
	in := domain.AddressInput{Label: "Home", Street: "1 rue X", ZipCode: "75001", City: "Paris", CountryCode: "FR", IsDefault: true}

	p := newParts()
	p.addresses.clearErr = errBoom
	_, err := p.useCases(&fakeEraser{}).AddAddress(bg(), alice, in)
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	p.addresses.createErr = errBoom
	_, err = p.useCases(&fakeEraser{}).AddAddress(bg(), alice, in)
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	p.addresses.listErr = errBoom
	_, err = p.useCases(&fakeEraser{}).ListMyAddresses(bg(), alice)
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	assert.Error(t, p.useCases(&fakeEraser{}).DeleteAddress(bg(), alice, "missing"))

	p = newParts()
	uc := p.useCases(&fakeEraser{})
	created, err := uc.AddAddress(bg(), alice, in)
	require.NoError(t, err)
	p.addresses.deleteErr = errBoom
	assert.ErrorIs(t, uc.DeleteAddress(bg(), alice, created.ID), errBoom)
}

func TestFavoriteErrors(t *testing.T) {
	p := newParts()
	uc := p.useCases(&fakeEraser{})
	_, err := uc.AddFavorite(bg(), alice, "pizza", "x")
	assert.Error(t, err, "unknown kind")

	p.favorites.createErr = errBoom
	_, err = uc.AddFavorite(bg(), alice, domain.FavoriteKindDish, "d1")
	assert.ErrorIs(t, err, errBoom)

	p.favorites.listErr = errBoom
	_, err = uc.ListMyFavorites(bg(), alice)
	assert.ErrorIs(t, err, errBoom)

	p.favorites.deleteErr = errBoom
	assert.ErrorIs(t, uc.RemoveFavorite(bg(), alice, domain.FavoriteKindDish, "d1"), errBoom)
}

func TestNotificationErrors(t *testing.T) {
	p := newParts()
	p.notifications.getErr = errBoom
	_, err := p.useCases(&fakeEraser{}).GetMyNotificationPreferences(bg(), alice)
	assert.ErrorIs(t, err, errBoom, "a real failure is not hidden behind the defaults")

	p = newParts()
	p.notifications.upsertErr = errBoom
	_, err = p.useCases(&fakeEraser{}).UpdateMyNotificationPreferences(bg(), alice, domain.NotificationPreferencesInput{})
	assert.ErrorIs(t, err, errBoom)
}

func TestUploadMyAvatarErrors(t *testing.T) {
	uc := newParts().useCases(&fakeEraser{})
	_, err := uc.UploadMyAvatar(bg(), alice, iotestErrReader{})
	assert.ErrorIs(t, err, errBoom, "read failure")

	_, err = uc.UploadMyAvatar(bg(), alice, bytes.NewReader(nil))
	assert.Error(t, err, "empty")

	big := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, MaxAvatarBytes)...)
	_, err = uc.UploadMyAvatar(bg(), alice, bytes.NewReader(big))
	assert.Error(t, err, "too big")

	p := newParts()
	p.profiles.getErr = errBoom
	_, err = p.useCases(&fakeEraser{}).UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	assert.ErrorIs(t, err, errBoom)

	p = newParts()
	p.avatars.putErr = errBoom
	_, err = p.useCases(&fakeEraser{}).UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	assert.ErrorIs(t, err, errBoom)
}

func TestUploadMyAvatarRollsBackWhenTheProfileCannotBeSaved(t *testing.T) {
	p := newParts()
	uc := p.useCases(&fakeEraser{})
	_, err := uc.GetMyProfile(bg(), alice)
	require.NoError(t, err)
	p.profiles.updateErr = errBoom

	_, err = uc.UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	assert.ErrorIs(t, err, errBoom)
	assert.Empty(t, p.avatars.objects, "the orphan image is removed")
}

func TestUploadMyAvatarSurvivesAFailedCleanupOfThePreviousImage(t *testing.T) {
	p := newParts()
	uc := p.useCases(&fakeEraser{})
	_, err := uc.UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	require.NoError(t, err)
	p.avatars.deleteErr = errBoom

	profile, err := uc.UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	require.NoError(t, err)
	assert.NotEmpty(t, profile.AvatarURL)
}

func TestExportMyDataErrors(t *testing.T) {
	cases := map[string]func(*parts){
		"profile":   func(p *parts) { p.profiles.getErr = errBoom },
		"addresses": func(p *parts) { p.addresses.listErr = errBoom },
		"favorites": func(p *parts) { p.favorites.listErr = errBoom },
		"notifs":    func(p *parts) { p.notifications.getErr = errBoom },
	}
	for name, inject := range cases {
		t.Run(name, func(t *testing.T) {
			p := newParts()
			inject(p)
			_, err := p.useCases(&fakeEraser{}).ExportMyData(bg(), alice)
			assert.ErrorIs(t, err, errBoom)
		})
	}

	t.Run("settings", func(t *testing.T) {
		uc := NewUseCases(Deps{Profiles: settingsProfiles{fakeProfiles: newFakeProfiles(), err: errBoom},
			Addresses: newFakeAddresses(), Favorites: newFakeFavorites(), Notifications: newFakeNotificationPreferences()})
		_, err := uc.ExportMyData(bg(), alice)
		assert.ErrorIs(t, err, errBoom)
	})

	t.Run("includes settings when supported", func(t *testing.T) {
		uc := NewUseCases(Deps{Profiles: settingsProfiles{fakeProfiles: newFakeProfiles()},
			Addresses: newFakeAddresses(), Favorites: newFakeFavorites(), Notifications: newFakeNotificationPreferences()})
		data, err := uc.ExportMyData(bg(), alice)
		require.NoError(t, err)
		require.NotNil(t, data.Settings)
		assert.Nil(t, data.Notifications, "missing preferences are simply absent")
	})
}

func TestEraseUserErrors(t *testing.T) {
	p := newParts()
	assert.Error(t, p.useCases(&fakeEraser{}).EraseUser(bg(), ""))

	p = newParts()
	uc := p.useCases(&fakeEraser{})
	_, err := uc.UploadMyAvatar(bg(), alice, bytes.NewReader(pngBytes))
	require.NoError(t, err)
	p.avatars.deleteErr = errBoom
	eraser := &fakeEraser{}
	uc = p.useCases(eraser)
	assert.ErrorIs(t, uc.EraseUser(bg(), alice.UserID), errBoom)
	assert.Empty(t, eraser.erased, "data is kept when the avatar cannot be deleted, so the erasure can be retried")

	p = newParts()
	assert.ErrorIs(t, p.useCases(errEraser{errBoom}).EraseUser(bg(), alice.UserID), errBoom)
}

type iotestErrReader struct{}

func (iotestErrReader) Read([]byte) (int, error) { return 0, errBoom }
