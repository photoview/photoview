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

func TestMyMediaGeoJSONIncludesVideoThumbnails(t *testing.T) {
	db := test_utils.DatabaseTest(t)
	user := models.User{
		Username: "viewer",
		Albums:   []models.Album{{Title: "Trips", Path: "/trips"}},
	}
	require.NoError(t, db.Create(&user).Error)

	lat, long := 48.5, -3.25
	photoThumb := models.MediaURL{Purpose: models.PhotoThumbnail, MediaName: "photo-thumb.jpg"}
	videoThumb := models.MediaURL{Purpose: models.VideoThumbnail, MediaName: "video-thumb.jpg"}
	media := []models.Media{
		{
			AlbumID:  user.Albums[0].ID,
			Type:     models.MediaTypePhoto,
			Path:     "/trips/photo.jpg",
			Exif:     &models.MediaEXIF{GPSLatitude: &lat, GPSLongitude: &long},
			MediaURL: []models.MediaURL{photoThumb},
		},
		{
			AlbumID: user.Albums[0].ID,
			Type:    models.MediaTypeVideo,
			Path:    "/trips/video.mp4",
			Exif:    &models.MediaEXIF{GPSLatitude: &lat, GPSLongitude: &long},
			MediaURL: []models.MediaURL{
				{Purpose: models.VideoWeb, MediaName: "video.mp4"},
				videoThumb,
			},
		},
	}
	require.NoError(t, db.Create(&media).Error)

	r := &queryResolver{Resolver: &Resolver{database: db}}
	ctx := auth.AddUserToContext(context.Background(), &user)
	result, err := r.MyMediaGeoJSON(ctx)
	require.NoError(t, err)

	features := result.(geoJSONFeatureCollection).Features
	require.Len(t, features, 2)
	var thumbnails []string
	for _, feature := range features {
		assert.Equal(t, [2]float64{long, lat}, feature.Geometry.Coordinates)
		properties := feature.Properties.(geoJSONMediaProperties)
		thumbnails = append(thumbnails, properties.Thumbnail.URL)
	}
	assert.ElementsMatch(t, []string{photoThumb.URL(), videoThumb.URL()}, thumbnails)
}
