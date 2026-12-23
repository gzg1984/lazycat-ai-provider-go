package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// ProviderStore is the persistence boundary implemented by the host application.
type ProviderStore interface {
	LoadAIProviders(context.Context) ([]Provider, string, error)
	SaveAIProviders(context.Context, []Provider, string) error
}

// DeploymentsURLResolver supplies the Lazycat deployment API URL for a request.
type DeploymentsURLResolver func(*http.Request) (string, error)

// RegisterHTTPHandlers adds provider-management routes below prefix.
func RegisterHTTPHandlers(
	mux *http.ServeMux,
	store ProviderStore,
	prefix string,
	resolveDeploymentsURL DeploymentsURLResolver,
) {
	handler := &httpHandler{
		store:                 store,
		resolveDeploymentsURL: resolveDeploymentsURL,
		client:                &http.Client{Timeout: 10 * time.Second},
	}
	prefix = strings.TrimRight(prefix, "/")
	mux.HandleFunc(prefix+"/providers", handler.providers)
	mux.HandleFunc(prefix+"/providers/models", handler.models)
	mux.HandleFunc(prefix+"/lazycat/providers", handler.lazycatProviders)
}

type httpHandler struct {
	store                 ProviderStore
	resolveDeploymentsURL DeploymentsURLResolver
	client                *http.Client
}

func (h *httpHandler) providers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		providers, activeID, err := h.store.LoadAIProviders(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"providers":       RedactAPIKeys(providers),
			"active_provider": activeID,
		})
	case http.MethodPost:
		var request struct {
			Providers []Provider `json:"providers"`
			ActiveID  string     `json:"active_provider"`
		}
		if err := decodeJSON(r, &request); err != nil || request.Providers == nil {
			writeError(w, http.StatusBadRequest, errors.New("invalid model Provider settings"))
			return
		}
		providers, err := NormalizeProviders(request.Providers, request.ActiveID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := h.store.SaveAIProviders(r.Context(), providers, request.ActiveID); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		saved, activeID, err := h.store.LoadAIProviders(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"providers":       RedactAPIKeys(saved),
			"active_provider": activeID,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (h *httpHandler) models(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	var request struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid model Provider discovery request"))
		return
	}
	request.APIKey = strings.TrimSpace(request.APIKey)
	if len(request.APIKey) > 4096 {
		writeError(w, http.StatusBadRequest, errors.New("API Key 长度不能超过 4096 个字符"))
		return
	}
	if request.APIKey == "" && strings.TrimSpace(request.ID) != "" {
		providers, _, err := h.store.LoadAIProviders(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		for _, item := range providers {
			if item.ID == request.ID {
				request.APIKey = item.APIKey
				break
			}
		}
	}
	models, err := DiscoverModels(r.Context(), request.Type, request.BaseURL, request.APIKey, h.client)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (h *httpHandler) lazycatProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	if h.resolveDeploymentsURL == nil {
		writeError(w, http.StatusBadGateway, errors.New("懒猫算力仓地址解析器未配置"))
		return
	}
	deploymentsURL, err := h.resolveDeploymentsURL(r)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	providers, err := DiscoverLazycatProviders(r.Context(), deploymentsURL, h.client)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": providers,
		"preferred": SelectPreferredLazycatProvider(providers),
	})
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(target)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	http.Error(w, err.Error(), status)
}
