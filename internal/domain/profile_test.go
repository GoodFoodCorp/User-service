package domain

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertCode(t *testing.T, err error, code ErrorCode) {
	t.Helper()
	var derr *Error
	require.True(t, errors.As(err, &derr), "want a domain error, got %v", err)
	assert.Equal(t, code, derr.Code)
}

func intp(n int) *int { return &n }

func TestNewProfile(t *testing.T) {
	p, err := NewProfile("u1")
	require.NoError(t, err)
	assert.Equal(t, "u1", p.UserID)
	assert.False(t, p.CreatedAt.IsZero())

	for _, id := range []string{"", "   "} {
		_, err := NewProfile(id)
		assertCode(t, err, ErrCodeValidation)
	}
}

func TestProfileUpdate(t *testing.T) {
	t.Run("trims what it stores", func(t *testing.T) {
		p, _ := NewProfile("u1")
		require.NoError(t, p.Update(ProfileInput{FirstName: " Marie ", LastName: "Dupont\n", Phone: " 0601020304 ", Age: intp(34)}))
		assert.Equal(t, "Marie", p.FirstName)
		assert.Equal(t, "Dupont", p.LastName)
		assert.Equal(t, "0601020304", p.Phone)
		assert.Equal(t, 34, *p.Age)
	})

	t.Run("age bounds", func(t *testing.T) {
		for _, age := range []int{0, 120} {
			p, _ := NewProfile("u1")
			require.NoError(t, p.Update(ProfileInput{Age: intp(age)}), "age %d", age)
		}
		for _, age := range []int{-1, 121} {
			p, _ := NewProfile("u1")
			assertCode(t, p.Update(ProfileInput{Age: intp(age)}), ErrCodeValidation)
		}
	})

	t.Run("phone length", func(t *testing.T) {
		p, _ := NewProfile("u1")
		require.NoError(t, p.Update(ProfileInput{Phone: strings.Repeat("1", 30)}))
		assertCode(t, p.Update(ProfileInput{Phone: strings.Repeat("1", 31)}), ErrCodeValidation)
	})

	t.Run("a refused update changes nothing", func(t *testing.T) {
		p, _ := NewProfile("u1")
		require.NoError(t, p.Update(ProfileInput{FirstName: "Marie"}))
		assertCode(t, p.Update(ProfileInput{FirstName: "Hacker", Age: intp(500)}), ErrCodeValidation)
		assert.Equal(t, "Marie", p.FirstName)
	})
}

func TestSetAvatar(t *testing.T) {
	p, _ := NewProfile("u1")
	before := p.UpdatedAt
	p.SetAvatar("https://cdn.test/a.png")
	assert.Equal(t, "https://cdn.test/a.png", p.AvatarURL)
	assert.False(t, p.UpdatedAt.Before(before))
}

func TestNewAddress(t *testing.T) {
	t.Run("defaults the label and country, trims, uppercases the country", func(t *testing.T) {
		a, err := NewAddress("u1", AddressInput{Street: " 10 rue de Rivoli ", ZipCode: " 75001 ", City: " Paris "})
		require.NoError(t, err)
		assert.Equal(t, "Domicile", a.Label)
		assert.Equal(t, "FR", a.CountryCode)
		assert.Equal(t, "10 rue de Rivoli", a.Street)
		assert.Equal(t, "75001", a.ZipCode)
		assert.Equal(t, "Paris", a.City)
		assert.NotEmpty(t, a.ID)

		b, err := NewAddress("u1", AddressInput{Street: "x", City: "y", CountryCode: " be ", Label: "Bureau"})
		require.NoError(t, err)
		assert.Equal(t, "BE", b.CountryCode)
		assert.Equal(t, "Bureau", b.Label)
	})

	t.Run("requires an owner, a street and a city", func(t *testing.T) {
		for name, tc := range map[string]struct {
			user string
			in   AddressInput
		}{
			"no user":      {"", AddressInput{Street: "x", City: "y"}},
			"blank street": {"u1", AddressInput{Street: "  ", City: "y"}},
			"blank city":   {"u1", AddressInput{Street: "x", City: ""}},
		} {
			_, err := NewAddress(tc.user, tc.in)
			assertCode(t, err, ErrCodeValidation)
			_ = name
		}
	})

	t.Run("deliveries are limited to the European Union", func(t *testing.T) {
		for _, c := range []string{"FR", "DE", "ES", "SE", "LU"} {
			_, err := NewAddress("u1", AddressInput{Street: "x", City: "y", CountryCode: c})
			require.NoError(t, err, c)
		}
		for _, c := range []string{"US", "GB", "CH", "XX", "FRA"} {
			_, err := NewAddress("u1", AddressInput{Street: "x", City: "y", CountryCode: c})
			assertCode(t, err, ErrCodeValidation)
		}
	})

	t.Run("covers the 27 member states", func(t *testing.T) {
		assert.Len(t, euCountryNames, 27)
	})
}

func TestFullAddressAndOwnership(t *testing.T) {
	a, _ := NewAddress("u1", AddressInput{Street: "10 rue de Rivoli", ZipCode: "75001", City: "Paris"})
	assert.Equal(t, "10 rue de Rivoli, 75001 Paris, France", a.FullAddress())
	assert.True(t, a.IsOwnedBy("u1"))
	assert.False(t, a.IsOwnedBy("u2"))

	be, _ := NewAddress("u1", AddressInput{Street: "Grand-Place 1", City: "Bruxelles", CountryCode: "BE"})
	assert.Equal(t, "Grand-Place 1, Bruxelles, Belgique", be.FullAddress())

	assert.Equal(t, "Paris", (&Address{City: "Paris"}).FullAddress())
}

func TestNewFavorite(t *testing.T) {
	f, err := NewFavorite("u1", FavoriteKindDish, "dish-1")
	require.NoError(t, err)
	assert.Equal(t, "u1", f.UserID)
	assert.NotEmpty(t, f.ID)

	_, err = NewFavorite("u1", FavoriteKindRestaurant, "r1")
	require.NoError(t, err)
	for _, bad := range []struct {
		user, target string
		kind         FavoriteKind
	}{{"", "t", FavoriteKindDish}, {"u1", "t", "chef"}, {"u1", "t", ""}, {"u1", "", FavoriteKindDish}} {
		_, err := NewFavorite(bad.user, bad.kind, bad.target)
		assertCode(t, err, ErrCodeValidation)
	}
}

func TestErrorMessages(t *testing.T) {
	assert.Equal(t, "FORBIDDEN: nope", NewForbiddenError("nope").Error())
	assert.Equal(t, "NOT_FOUND: x", NewNotFoundError("x").Error())
}
