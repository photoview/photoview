package resolvers

import (
	"context"
	"testing"

	"github.com/photoview/photoview/api/graphql/auth"
	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChangeUserPreferencesDefaultAlbumSorting(t *testing.T) {
	test_utils.FilesystemTest(t)
	db := test_utils.DatabaseTest(t)

	pass := "1234"
	user, err := models.RegisterUser(db, "test_user", &pass, false)
	require.NoError(t, err)

	resolver := &Resolver{database: db}
	mutation := &mutationResolver{resolver}
	query := &queryResolver{resolver}
	ctx := auth.AddUserToContext(context.Background(), user)

	orderBy := "title"
	desc := models.OrderDirectionDesc
	language := string(models.LanguageTranslationDanish)

	prefs, err := query.MyUserPreferences(ctx)
	require.NoError(t, err)
	assert.Nil(t, prefs.DefaultAlbumOrderBy)
	assert.Nil(t, prefs.DefaultAlbumOrderDirection)

	_, err = mutation.ChangeUserPreferences(ctx, nil, &orderBy, &desc)
	require.NoError(t, err)

	// changing one preference must not reset the others
	_, err = mutation.ChangeUserPreferences(ctx, &language, nil, nil)
	require.NoError(t, err)

	assertSaved := func() {
		t.Helper()
		prefs, err := query.MyUserPreferences(ctx)
		require.NoError(t, err)
		if assert.NotNil(t, prefs.Language) {
			assert.Equal(t, models.LanguageTranslationDanish, *prefs.Language)
		}
		if assert.NotNil(t, prefs.DefaultAlbumOrderBy) {
			assert.Equal(t, "title", *prefs.DefaultAlbumOrderBy)
		}
		if assert.NotNil(t, prefs.DefaultAlbumOrderDirection) {
			assert.Equal(t, models.OrderDirectionDesc, *prefs.DefaultAlbumOrderDirection)
		}
	}
	assertSaved()

	invalid := "path"
	_, err = mutation.ChangeUserPreferences(ctx, nil, &invalid, nil)
	assert.Error(t, err)
	assertSaved()
}
