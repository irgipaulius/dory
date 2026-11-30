package httpapi

const openAPISpec = `{
  "openapi": "3.0.3",
  "info": {
    "title": "Dory",
    "version": "1.0.0",
    "description": "Self-hosted translation API. Send Authorization: Bearer <token>. Anonymous calls are limited to the try-it box."
  },
  "servers": [{ "url": "https://dory-api.hyperreader.eu" }],
  "paths": {
    "/health": {"get": {"summary": "Liveness. 200 even while the engine is building.", "responses": {"200": {"description": "ok"}}}},
    "/v1/translate": {"post": {"summary": "Translate a string or a batch of up to 32 strings.", "responses": {"200": {"description": "translations"}, "401": {"description": "token"}, "429": {"description": "quota"}, "503": {"description": "engine"}}}},
    "/v1/detect": {"post": {"summary": "Detect the language of text.", "responses": {"200": {"description": "language"}}}},
    "/v1/languages": {"get": {"summary": "Installed pairs and the default target.", "responses": {"200": {"description": "pairs"}}}},
    "/v1/access-requests": {"post": {"summary": "Ask the operator for a token.", "responses": {"201": {"description": "pending"}}}}
  }
}
`
