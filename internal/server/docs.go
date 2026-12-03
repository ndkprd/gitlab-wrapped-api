package server

import (
	_ "embed"
	"net/http"
)

//go:embed openapi.yml
var openAPISpec []byte

const docsPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>GitLab Wrapped API</title>
</head>
<body>
  <script id="api-reference" data-url="/openapi.yml"></script>
  <script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.81.0"></script>
</body>
</html>
`

func handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(openAPISpec)
}

func handleDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(docsPage))
}
