package graphql_endpoint

import (
	"time"

	graphql_handler "github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	photoview_graphql "github.com/photoview/photoview/api/graphql"
	"github.com/photoview/photoview/api/graphql/auth"
	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/graphql/resolvers"
	"github.com/photoview/photoview/api/server"
	"github.com/photoview/photoview/api/utils"
	"github.com/vektah/gqlparser/v2/ast"
	"gorm.io/gorm"
)

const (
	// The most complex operation in the bundled UI has complexity 66 before
	// password operation costs are added.
	queryComplexityLimit = 200

	// Password operations hash or compare passwords with bcrypt, so they cost
	// much more than ordinary fields.
	passwordOperationCost = 50
)

func passwordOperationComplexity(childComplexity int, hasPassword bool) int {
	if hasPassword {
		return childComplexity + passwordOperationCost
	}

	return childComplexity + 1
}

func GraphqlEndpoint(db *gorm.DB) *graphql_handler.Server {
	graphqlResolver := resolvers.NewRootResolver(db)
	graphqlDirective := photoview_graphql.DirectiveRoot{}
	graphqlDirective.IsAdmin = photoview_graphql.IsAdmin
	graphqlDirective.IsAuthorized = photoview_graphql.IsAuthorized

	complexity := photoview_graphql.ComplexityRoot{}
	complexity.Query.ShareToken = func(childComplexity int, credentials models.ShareTokenCredentials) int {
		return passwordOperationComplexity(childComplexity, credentials.Password != nil)
	}
	complexity.Query.ShareTokenValidatePassword = func(childComplexity int, credentials models.ShareTokenCredentials) int {
		return passwordOperationComplexity(childComplexity, credentials.Password != nil)
	}
	complexity.Query.Album = func(childComplexity int, _ int, tokenCredentials *models.ShareTokenCredentials) int {
		if tokenCredentials == nil {
			return passwordOperationComplexity(childComplexity, false)
		}

		return passwordOperationComplexity(childComplexity, tokenCredentials.Password != nil)
	}
	complexity.Query.Media = func(childComplexity int, _ int, tokenCredentials *models.ShareTokenCredentials) int {
		if tokenCredentials == nil {
			return passwordOperationComplexity(childComplexity, false)
		}

		return passwordOperationComplexity(childComplexity, tokenCredentials.Password != nil)
	}
	complexity.Mutation.AuthorizeUser = func(childComplexity int, _ string, _ string) int {
		return passwordOperationComplexity(childComplexity, true)
	}
	complexity.Mutation.CreateUser = func(childComplexity int, _ string, password *string, _ bool, _ *string) int {
		return passwordOperationComplexity(childComplexity, password != nil)
	}
	complexity.Mutation.InitialSetupWizard = func(childComplexity int, _ string, _ string, _ string) int {
		return passwordOperationComplexity(childComplexity, true)
	}
	complexity.Mutation.ProtectShareToken = func(childComplexity int, _ string, password *string) int {
		return passwordOperationComplexity(childComplexity, password != nil)
	}
	complexity.Mutation.ShareAlbum = func(childComplexity int, _ int, _ *time.Time, password *string, _ *string) int {
		return passwordOperationComplexity(childComplexity, password != nil)
	}
	complexity.Mutation.ShareMedia = func(childComplexity int, _ int, _ *time.Time, password *string, _ *string) int {
		return passwordOperationComplexity(childComplexity, password != nil)
	}
	complexity.Mutation.UpdateUser = func(childComplexity int, _ int, _ *string, password *string, _ *bool) int {
		return passwordOperationComplexity(childComplexity, password != nil)
	}

	graphqlConfig := photoview_graphql.Config{
		Resolvers:  &graphqlResolver,
		Directives: graphqlDirective,
		Complexity: complexity,
	}

	graphqlServer := graphql_handler.New(photoview_graphql.NewExecutableSchema(graphqlConfig))
	graphqlServer.AddTransport(transport.Websocket{
		KeepAlivePingInterval: 10 * time.Second,
		Implementation:        server.WebsocketImplementation(utils.DevelopmentMode()),
		InitFunc:              auth.AuthWebsocketInit(),
	})
	graphqlServer.AddTransport(transport.Options{})
	graphqlServer.AddTransport(transport.GET{})
	graphqlServer.AddTransport(transport.POST{})
	graphqlServer.AddTransport(transport.MultipartForm{})

	graphqlServer.SetQueryCache(lru.New[*ast.QueryDocument](1000))

	graphqlServer.Use(extension.FixedComplexityLimit(queryComplexityLimit))

	graphqlServer.Use(extension.AutomaticPersistedQuery{
		Cache: lru.New[string](100),
	})

	if utils.DevelopmentMode() {
		graphqlServer.Use(extension.Introspection{})
	}

	return graphqlServer
}
