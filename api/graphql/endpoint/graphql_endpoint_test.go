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

func performGraphQLRequest(t *testing.T, handler http.Handler, query string, variables map[string]any) *httptest.ResponseRecorder {
	t.Helper()

	payload := map[string]any{"query": query}
	if variables != nil {
		payload["variables"] = variables
	}

	body, err := json.Marshal(payload)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "/query", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	return recorder
}

func TestGraphqlEndpointRejectsRepeatedPasswordOperations(t *testing.T) {
	tests := []struct {
		name      string
		operation string
		field     string
	}{
		{"shareTokenValidatePassword", "query", `shareTokenValidatePassword(credentials: {token: "token", password: "password"})`},
		{"shareToken", "query", `shareToken(credentials: {token: "token", password: "password"}) { token }`},
		{"album", "query", `album(id: 1, tokenCredentials: {token: "token", password: "password"}) { id }`},
		{"media", "query", `media(id: 1, tokenCredentials: {token: "token", password: "password"}) { id }`},
		{"authorizeUser", "mutation", `authorizeUser(username: "user", password: "password") { success }`},
		{"protectShareToken", "mutation", `protectShareToken(token: "token", password: "password") { token }`},
		{"shareAlbum", "mutation", `shareAlbum(albumId: 1, password: "password") { token }`},
		{"shareMedia", "mutation", `shareMedia(mediaId: 1, password: "password") { token }`},
		{"createUser", "mutation", `createUser(username: "user", password: "password", admin: false) { id }`},
		{"updateUser", "mutation", `updateUser(id: 1, username: "user", password: "password") { id }`},
		{"initialSetupWizard", "mutation", `initialSetupWizard(username: "user", password: "password", rootPath: "/tmp") { success }`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := graphql_endpoint.GraphqlEndpoint(nil)
			query := operationWithAliases(test.operation, test.field, 5)

			recorder := performGraphQLRequest(t, server, query, nil)

			assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
			assert.Contains(t, recorder.Body.String(), `"data":null`)
		})
	}
}

func TestGraphqlEndpointChargesPasswordFromVariables(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases(
		"query($credentials: ShareTokenCredentials!)",
		`shareToken(credentials: $credentials) { token }`,
		5,
	)

	recorder := performGraphQLRequest(t, server, query, map[string]any{
		"credentials": map[string]any{
			"token":    "token",
			"password": "password",
		},
	})

	assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
	assert.Contains(t, recorder.Body.String(), `"data":null`)
}

func TestGraphqlEndpointRejectsQueryAboveComplexityLimit(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("query", "mapboxToken", 201)

	recorder := performGraphQLRequest(t, server, query, nil)

	assert.Contains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
	assert.Contains(t, recorder.Body.String(), `"data":null`)
}

func TestGraphqlEndpointAllowsQueryBelowComplexityLimit(t *testing.T) {
	server := graphql_endpoint.GraphqlEndpoint(nil)
	query := operationWithAliases("query", "mapboxToken", 100)

	recorder := performGraphQLRequest(t, server, query, nil)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
}
