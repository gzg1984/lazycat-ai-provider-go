package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoverLazycatProvidersAndPreference(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q, want application/json", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"deployments": [
				{"id":"other","name":"Other model","modelId":"other-model","category":"llm","deploymentStatus":"succeeded","runtimeStatus":"running","accessible":true,"packageId":"other.package","api":{"protocol":"openai-chat","baseUrl":"https://models.example/v1/"}},
				{"id":"preferred","name":"Preferred model","modelId":"qwen-3.8-27b-awq","category":"llm","deploymentStatus":"succeeded","runtimeStatus":"running","accessible":true,"packageId":"cloud.lazycat.aipod.qwen38-27b","api":{"protocol":"openai-chat","baseUrl":"https://qwen.example/v1","apiKey":"secret"}},
				{"id":"stopped","modelId":"stopped","category":"llm","deploymentStatus":"succeeded","runtimeStatus":"stopped","api":{"baseUrl":"https://stopped.example/v1"}},
				{"id":"private","modelId":"private","category":"llm","deploymentStatus":"succeeded","runtimeStatus":"running","accessible":false,"api":{"baseUrl":"https://private.example/v1"}},
				{"id":"image","modelId":"image","category":"image","deploymentStatus":"succeeded","runtimeStatus":"running","api":{"baseUrl":"https://image.example/v1"}},
				{"id":"other-api","modelId":"other-api","category":"llm","deploymentStatus":"succeeded","runtimeStatus":"running","api":{"protocol":"ollama","baseUrl":"https://other-api.example/v1"}}
			]
		}`))
	}))
	defer server.Close()

	providers, err := DiscoverLazycatProviders(context.Background(), server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 2 {
		t.Fatalf("provider count = %d, want 2", len(providers))
	}
	if providers[1].BaseURL != "https://qwen.example/v1" {
		t.Fatalf("normalized base URL = %q", providers[1].BaseURL)
	}
	preferred := SelectPreferredLazycatProvider(providers)
	if preferred == nil || preferred.ID != "lazycat:preferred" {
		t.Fatalf("preferred provider = %+v", preferred)
	}
}

func TestLazycatDeploymentsURL(t *testing.T) {
	got, err := LazycatDeploymentsURL("ruozhifile-lpk.box.example", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://ai.box.example/api/v1/model-deployments"; got != want {
		t.Fatalf("deployment URL = %q, want %q", got, want)
	}
	if _, err := LazycatDeploymentsURL("localhost:3000", ""); err == nil {
		t.Fatal("localhost must not be used to infer a deployment URL")
	}
	if got, err := LazycatDeploymentsURL("localhost:3000", "https://ai.box.example/api/v1/model-deployments"); err != nil || got != "https://ai.box.example/api/v1/model-deployments" {
		t.Fatalf("explicit deployment URL = %q, %v", got, err)
	}
}

func TestNormalizeProvidersAndRedactAPIKeys(t *testing.T) {
	providers, err := NormalizeProviders([]Provider{{
		ID: "manual:legacy", Name: "Legacy", BaseURL: "https://api.example/v1",
		Model: "legacy-model", APIKey: "secret",
	}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if providers[0].Type != "cloud" || len(providers[0].Models) != 1 {
		t.Fatalf("legacy provider was not normalized: %+v", providers[0])
	}
	redacted := RedactAPIKeys(providers)
	if redacted[0].APIKey != "" || !redacted[0].APIKeySet || providers[0].APIKey != "secret" {
		t.Fatalf("API key redaction failed: redacted=%+v original=%+v", redacted[0], providers[0])
	}
	if _, err := NormalizeProviders([]Provider{{
		ID: "bad", Name: "Bad URL", BaseURL: "https://api.example/v1?key=secret", Model: "test",
	}}, ""); err == nil {
		t.Fatal("provider URL query strings must be rejected")
	}
}

func TestDiscoverModels(t *testing.T) {
	t.Run("cloud OpenAI compatible", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				t.Errorf("request path = %q", r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
				t.Errorf("Authorization = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"z-model"},{"id":"a-model"},{"id":"a-model"}]}`))
		}))
		defer server.Close()

		models, err := DiscoverModels(context.Background(), "cloud", server.URL+"/v1", "test-key", server.Client())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(models, ",") != "a-model,z-model" {
			t.Fatalf("models = %v", models)
		}
	})

	t.Run("local Ollama", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/tags" {
				t.Errorf("request path = %q", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen:latest"},{"model":"llama3"}]}`))
		}))
		defer server.Close()

		models, err := DiscoverModels(context.Background(), "local", server.URL, "", server.Client())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(models, ",") != "qwen:latest,llama3" {
			t.Fatalf("models = %v", models)
		}
	})
}

type memoryStore struct {
	providers []Provider
	activeID  string
}

func (s *memoryStore) LoadAIProviders(context.Context) ([]Provider, string, error) {
	return append([]Provider(nil), s.providers...), s.activeID, nil
}

func (s *memoryStore) SaveAIProviders(_ context.Context, providers []Provider, activeID string) error {
	s.providers = append([]Provider(nil), providers...)
	s.activeID = activeID
	return nil
}

func TestHTTPHandlersRedactKeysAndDiscoverLazycat(t *testing.T) {
	store := &memoryStore{providers: []Provider{{
		ID: "manual:test", Name: "Test", BaseURL: "https://api.example/v1",
		Model: "test-model", Models: []string{"test-model"}, APIKey: "secret",
	}}}
	deployments := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"deployments":[]}`))
	}))
	defer deployments.Close()

	mux := http.NewServeMux()
	RegisterHTTPHandlers(mux, store, "/api/ai", func(*http.Request) (string, error) {
		return deployments.URL, nil
	})

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/ai/providers", nil))
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "secret") {
		t.Fatalf("provider response leaked a key or returned an error: %d %s", response.Code, response.Body.String())
	}
	var got struct {
		Providers []Provider `json:"providers"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Providers) != 1 || !got.Providers[0].APIKeySet {
		t.Fatalf("provider response = %+v", got.Providers)
	}

	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/ai/lazycat/providers", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"providers":[]`) {
		t.Fatalf("Lazycat discovery response = %d %s", response.Code, response.Body.String())
	}
}
