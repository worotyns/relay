// Package api embeds the OpenAPI contract.
package api

import _ "embed"

// OpenAPI is the OpenAPI 3.1 document served at /api/openapi.json.
//
//go:embed openapi.yaml
var OpenAPI []byte
