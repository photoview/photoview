package resolvers

import (
	"context"
	"testing"

	"github.com/photoview/photoview/api/graphql/auth"
	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createUserWithTokens(t *testing.T, db *gorm.DB, username string, count int) (*models.User, []string) {
	t.Helper()

	password := "old password"
	user, err := models.RegisterUser(db, username, &password, false)
	require.NoError(t, err)

	tokens := make([]string, count)
	for i := range tokens {
		token, err := user.GenerateAccessToken(db)
		require.NoError(t, err)
		tokens[i] = token.Value
	}

	return user, tokens
}

func storedTokens(t *testing.T, db *gorm.DB) []string {
	t.Helper()

	var tokens []string
	require.NoError(t, db.Model(&models.AccessToken{}).Pluck("value", &tokens).Error)
	return tokens
}

func TestUpdateUserSessions(t *testing.T) {
	username, password, admin := "renamed", "new password", true

	tests := []struct {
		name          string
		username      *string
		password      *string
		admin         *bool
		sessionsEnded bool
	}{
		{name: "new password", password: &password, sessionsEnded: true},
		{name: "other fields", username: &username, admin: &admin, sessionsEnded: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := test_utils.DatabaseTest(t)
			resolver := &mutationResolver{&Resolver{database: db}}

			user, tokens := createUserWithTokens(t, db, "user", 2)
			_, otherTokens := createUserWithTokens(t, db, "other", 1)

			_, err := resolver.UpdateUser(context.Background(), user.ID, tt.username, tt.password, tt.admin)
			require.NoError(t, err)

			want := otherTokens
			if !tt.sessionsEnded {
				want = append(want, tokens...)
			}
			assert.ElementsMatch(t, want, storedTokens(t, db))
		})
	}
}

func TestLogout(t *testing.T) {
	db := test_utils.DatabaseTest(t)
	resolver := &mutationResolver{&Resolver{database: db}}

	_, tokens := createUserWithTokens(t, db, "user", 2)

	_, err := resolver.Logout(context.Background())
	assert.ErrorIs(t, err, auth.ErrUnauthorized)
	assert.ElementsMatch(t, tokens, storedTokens(t, db))

	ok, err := resolver.Logout(auth.AddAccessTokenToContext(context.Background(), tokens[0]))
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, tokens[1:], storedTokens(t, db))
}
