# Lazycat AI Provider Go

A dependency-free Go module for provider management in harness-style applications.
It provides a shared provider model, validation, cloud/Ollama model discovery,
Lazycat AI Pod deployment discovery, and reusable HTTP handlers.
This is currently a local module prototype and has not yet been published to
the Go module proxy.

The module does not own application settings, database schema, inference
prompting, or persistence. A host application implements `ProviderStore` and
registers the module's HTTP handlers.

## Import

```go
import provider "github.com/gzg1984/lazycat-ai-provider-go"
```

## HTTP routes

`RegisterHTTPHandlers` registers these routes beneath a caller-provided prefix:

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/providers` | Read providers with API keys redacted |
| `POST` | `/providers` | Validate and persist providers |
| `POST` | `/providers/models` | Discover models from cloud or Ollama |
| `GET` | `/lazycat/providers` | Discover accessible Lazycat AI Pod deployments |

```go
provider.RegisterHTTPHandlers(
    mux,
    providerStore,
    "/api/ai",
    func(r *http.Request) (string, error) {
        return provider.LazycatDeploymentsURL(
            r.Host,
            os.Getenv("LAZYCAT_AI_DEPLOYMENTS_URL"),
        )
    },
)
```

The store interface is intentionally small:

```go
type ProviderStore interface {
    LoadAIProviders(context.Context) ([]provider.Provider, string, error)
    SaveAIProviders(context.Context, []provider.Provider, string) error
}
```

The host controls persistence and should preserve an existing API key when an
incoming provider with the same ID has an empty key. `GET` responses redact
secrets and include an `api_key_set` flag.

## Discovery and validation

`DiscoverModels` supports OpenAI-compatible `/models` and Ollama `/api/tags`.
`DiscoverLazycatProviders` accepts a deployment API URL and returns only
accessible, running, OpenAI-compatible LLM deployments. The default preferred
deployment follows the package/model preferences in
[`provider.go`](./provider.go).

The server should derive the deployment URL from the Lazycat application host
or provide `LAZYCAT_AI_DEPLOYMENTS_URL`; do not call the AI Pod deployment API
directly from a browser.

## Relationship to `lazycat-ai-provider`

The public `lazycat-ai-provider` npm package is the framework-free Node.js
discovery client. This Go module implements the same deployment payload
contract for Go backends; it cannot import the JavaScript package. Provider
filtering and preference behavior should remain aligned across both modules.

In this repository, the module is located at
`modules/lazycat-ai-provider-go/`; `backend/go.mod` uses a local `replace`
directive while it is being developed. After publishing this module, consumers
can remove that local replacement and depend on its GitHub module path.

## Development

```sh
go test ./...
```
