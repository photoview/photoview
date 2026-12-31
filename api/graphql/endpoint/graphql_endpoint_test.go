package graphql_endpoint_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	graphql_endpoint "github.com/photoview/photoview/api/graphql/endpoint"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	test_utils.UnitTestRun(m)
}

func TestGraphqlEndpoint(t *testing.T) {
	db := test_utils.DatabaseTest(t)

	t.Run("creates server successfully", func(t *testing.T) {
		server := graphql_endpoint.GraphqlEndpoint(db)
		assert.NotNil(t, server)
	})
}

func operationWithAliases(operation string, field string, count int) string {
	aliases := make([]string, count)
	for i := range aliases {
		aliases[i] = fmt.Sprintf("q%d: %s", i, field)
	}

	return operation + " {\n" + strings.Join(aliases, "\n") + "\n}"
}

func performGraphQLRequest(t *testing.T, handler http.Handler, query string) *httptest.ResponseRecorder {
	t.Helper()

	body, err := json.Marshal(map[string]string{"query": query})
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "/query", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	return recorder
}

func TestGraphqlEndpointRejectsRepeatedSharePasswordChecks(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("query",
		`shareTokenValidatePassword(credentials: {token: "token", password: "password"})`,
		5,
	)

	recorder := performGraphQLRequest(t, server, query)

	assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
	assert.Contains(t, recorder.Body.String(), `"data":null`)
}

func TestGraphqlEndpointRejectsQueryAboveComplexityLimit(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("query", "mapboxToken", 201)

	recorder := performGraphQLRequest(t, server, query)

	assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
	assert.Contains(t, recorder.Body.String(), `"data":null`)
}

func TestGraphqlEndpointRejectsRepeatedLoginAttempts(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("mutation",
		`authorizeUser(username: "user", password: "password") { success }`,
		5,
	)

	recorder := performGraphQLRequest(t, server, query)

	assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
	assert.Contains(t, recorder.Body.String(), `"data":null`)
}

func TestGraphqlEndpointAllowsQueryBelowComplexityLimit(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("query", "mapboxToken", 100)

	recorder := performGraphQLRequest(t, server, query)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
}
