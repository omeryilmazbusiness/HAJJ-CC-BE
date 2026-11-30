// Package api holds the HTTP API's contract.
package api

import _ "embed"

// OpenAPI is the OpenAPI 3.1 description of the API. A test in this package
// keeps it in step with the routes the code registers.
//
//go:embed openapi.yaml
var OpenAPI []byte
