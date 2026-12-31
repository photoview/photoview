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

	// A share password check performs a bcrypt comparison, so it costs much
	// more than an ordinary field.
	bcryptComparisonComplexity = 50
)

func passwordOperationComplexity(childComplexity int, hasPassword bool) int {
	if hasPassword {
		return childComplexity + bcryptComparisonComplexity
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
