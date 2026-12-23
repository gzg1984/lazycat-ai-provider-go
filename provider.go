package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Provider is a persisted cloud, local, or Lazycat AI Pod model provider.
type Provider struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type,omitempty"`
	BaseURL       string   `json:"base_url"`
	Model         string   `json:"model"`
	Models        []string `json:"models,omitempty"`
	APIKey        string   `json:"api_key,omitempty"`
	APIKeySet     bool     `json:"api_key_set,omitempty"`
	Source        string   `json:"source,omitempty"`
	PackageID     string   `json:"package_id,omitempty"`
	RuntimeStatus string   `json:"runtime_status,omitempty"`
}

type deploymentPayload struct {
	Deployments []struct {
		ID               string `json:"id"`
		Key              string `json:"key"`
		Name             string `json:"name"`
		ModelID          string `json:"modelId"`
		Category         string `json:"category"`
		DeploymentStatus string `json:"deploymentStatus"`
		RuntimeStatus    string `json:"runtimeStatus"`
		Accessible       *bool  `json:"accessible"`
		PackageID        string `json:"packageId"`
		API              struct {
			Protocol string `json:"protocol"`
			BaseURL  string `json:"baseUrl"`
			ModelID  string `json:"modelId"`
			APIKey   string `json:"apiKey"`
		} `json:"api"`
	} `json:"deployments"`
}

// NormalizeBaseURL validates and normalizes an HTTP(S) provider base URL.
func NormalizeBaseURL(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("Base URL 必须是无凭据、无查询参数的 http 或 https 地址")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// NormalizeProviders validates provider records and the active provider ID.
func NormalizeProviders(providers []Provider, activeID string) ([]Provider, error) {
	if len(providers) > 50 {
		return nil, errors.New("最多可管理 50 个模型 Provider")
	}
	normalized := make([]Provider, 0, len(providers))
	seenIDs := make(map[string]bool, len(providers))
	activeFound := activeID == ""
	for _, item := range providers {
		item.ID = strings.TrimSpace(item.ID)
		item.Name = strings.TrimSpace(item.Name)
		item.Model = strings.TrimSpace(item.Model)
		item.Type = strings.ToLower(strings.TrimSpace(item.Type))
		item.Source = strings.ToLower(strings.TrimSpace(item.Source))
		item.APIKey = strings.TrimSpace(item.APIKey)
		if item.Type == "" {
			if item.Source == "lazycat" {
				item.Type = "lazycat"
			} else {
				item.Type = "cloud"
			}
		}
		if item.Type != "cloud" && item.Type != "local" && item.Type != "lazycat" {
			return nil, fmt.Errorf("Provider %q 的类型无效", item.Name)
		}
		if item.ID == "" || len(item.ID) > 200 {
			return nil, errors.New("模型 Provider 必须包含有效 ID")
		}
		if seenIDs[item.ID] {
			return nil, errors.New("模型 Provider ID 不能重复")
		}
		seenIDs[item.ID] = true
		if item.Name == "" || len(item.Name) > 100 || item.Model == "" || len(item.Model) > 200 {
			return nil, errors.New("模型 Provider 名称和模型 ID 不能为空")
		}
		baseURL, err := NormalizeBaseURL(item.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("Provider %q：%w", item.Name, err)
		}
		item.BaseURL = baseURL
		if len(item.APIKey) > 4096 {
			return nil, errors.New("API Key 长度不能超过 4096 个字符")
		}
		models, err := NormalizeModels(item.Models, item.Model)
		if err != nil {
			return nil, fmt.Errorf("Provider %q：%w", item.Name, err)
		}
		item.Models = models
		item.APIKeySet = item.APIKey != ""
		if item.ID == activeID {
			activeFound = true
		}
		normalized = append(normalized, item)
	}
	if !activeFound {
		return nil, errors.New("当前选中的模型 Provider 不存在")
	}
	return normalized, nil
}

// NormalizeModels removes empty and duplicate model IDs and retains the selected model.
func NormalizeModels(models []string, selected string) ([]string, error) {
	if len(models) > 500 {
		return nil, errors.New("单个 Provider 最多可管理 500 个模型")
	}
	normalized := make([]string, 0, len(models)+1)
	seen := make(map[string]bool, len(models)+1)
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if len(model) > 200 {
			return nil, errors.New("模型 ID 长度不能超过 200 个字符")
		}
		if !seen[model] {
			seen[model] = true
			normalized = append(normalized, model)
		}
	}
	if selected = strings.TrimSpace(selected); selected != "" {
		if len(selected) > 200 {
			return nil, errors.New("模型 ID 长度不能超过 200 个字符")
		}
		if !seen[selected] {
			normalized = append(normalized, selected)
		}
	}
	return normalized, nil
}

// RedactAPIKeys returns a copy with API key values removed and presence flags set.
func RedactAPIKeys(providers []Provider) []Provider {
	result := append([]Provider(nil), providers...)
	for i := range result {
		result[i].APIKeySet = result[i].APIKey != ""
		result[i].APIKey = ""
	}
	return result
}

// SourceKey makes a stable cache key for a provider/model selection.
func SourceKey(providerID, baseURL, model string) string {
	return "openai-compatible|" + strings.TrimSpace(providerID) + "|" +
		strings.TrimRight(strings.TrimSpace(baseURL), "/") + "|" + strings.TrimSpace(model)
}

// LazycatDeploymentsURL validates an override or derives the AI Pod API from the app host.
func LazycatDeploymentsURL(host, configuredURL string) (string, error) {
	if configured := strings.TrimSpace(configuredURL); configured != "" {
		parsed, err := url.Parse(configured)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", errors.New("LAZYCAT_AI_DEPLOYMENTS_URL 必须是有效的 http 或 https 地址")
		}
		return strings.TrimRight(parsed.String(), "/"), nil
	}

	host = strings.TrimSpace(host)
	if parsed, err := url.Parse("https://" + host); err == nil {
		host = parsed.Hostname()
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || net.ParseIP(host) != nil || host == "localhost" {
		return "", errors.New("无法从当前访问域名推导懒猫算力仓地址")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 3 {
		return "", errors.New("当前访问域名不包含可用的盒子域名")
	}
	for _, label := range labels {
		if label == "" {
			return "", errors.New("当前访问域名无效")
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '-' {
				return "", errors.New("当前访问域名无效")
			}
		}
	}
	return "https://ai." + strings.Join(labels[1:], ".") + "/api/v1/model-deployments", nil
}

// DiscoverModels lists models from an OpenAI-compatible or Ollama provider.
func DiscoverModels(ctx context.Context, providerType, baseURL, apiKey string, client *http.Client) ([]string, error) {
	providerType = strings.ToLower(strings.TrimSpace(providerType))
	if providerType != "cloud" && providerType != "local" {
		return nil, errors.New("仅支持查询云端或本地 Provider 的模型")
	}
	normalizedURL, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{}
	}
	parsed, err := url.Parse(normalizedURL)
	if err != nil {
		return nil, errors.New("Provider URL 无效")
	}
	if providerType == "local" {
		parsed.Path = strings.TrimRight(parsed.Path, "/") + "/api/tags"
	} else {
		path := strings.TrimRight(parsed.Path, "/")
		if strings.HasSuffix(path, "/chat/completions") {
			path = strings.TrimSuffix(path, "/chat/completions")
		}
		if !strings.HasSuffix(path, "/models") {
			path += "/models"
		}
		parsed.Path = path
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("无法创建模型查询请求：%w", err)
	}
	request.Header.Set("Accept", "application/json")
	if providerType == "cloud" && strings.TrimSpace(apiKey) != "" {
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("无法连接 Provider：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Provider 返回 HTTP %d", response.StatusCode)
	}
	if providerType == "local" {
		var payload struct {
			Models []struct {
				Name  string `json:"name"`
				Model string `json:"model"`
			} `json:"models"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&payload); err != nil {
			return nil, fmt.Errorf("无法解析本地模型列表：%w", err)
		}
		models := make([]string, 0, len(payload.Models))
		for _, model := range payload.Models {
			modelID := firstNonEmpty(strings.TrimSpace(model.Name), strings.TrimSpace(model.Model))
			if modelID != "" {
				models = append(models, modelID)
			}
		}
		models, err = NormalizeModels(models, "")
		if err != nil {
			return nil, err
		}
		if len(models) == 0 {
			return nil, errors.New("本地 Provider 没有可用模型")
		}
		return models, nil
	}

	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("无法解析云端模型列表：%w", err)
	}
	models := make([]string, 0, len(payload.Data))
	for _, model := range payload.Data {
		if modelID := strings.TrimSpace(model.ID); modelID != "" {
			models = append(models, modelID)
		}
	}
	models, err = NormalizeModels(models, "")
	if err != nil {
		return nil, err
	}
	sort.Strings(models)
	if len(models) == 0 {
		return nil, errors.New("云端 Provider 没有返回可用模型")
	}
	return models, nil
}

// DiscoverLazycatProviders reads accessible and running LLM deployments.
func DiscoverLazycatProviders(ctx context.Context, deploymentsURL string, client *http.Client) ([]Provider, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, deploymentsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("懒猫算力仓部署地址无效：%w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-cache")
	if client == nil {
		client = &http.Client{}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("查询懒猫算力仓模型失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("懒猫算力仓模型接口返回 HTTP %d", response.StatusCode)
	}
	if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "application/json") {
		return nil, errors.New("懒猫算力仓模型接口没有返回 JSON")
	}
	var payload deploymentPayload
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("无法解析懒猫算力仓模型列表：%w", err)
	}
	providers := make([]Provider, 0, len(payload.Deployments))
	for _, deployment := range payload.Deployments {
		if category := strings.ToLower(strings.TrimSpace(deployment.Category)); category != "" && category != "llm" {
			continue
		}
		if deployment.Accessible != nil && !*deployment.Accessible {
			continue
		}
		deploymentStatus := strings.ToLower(strings.TrimSpace(deployment.DeploymentStatus))
		runtimeStatus := strings.ToLower(strings.TrimSpace(deployment.RuntimeStatus))
		if runtimeStatus != "" {
			if runtimeStatus != "running" || deploymentStatus == "failed" {
				continue
			}
		} else if deploymentStatus != "succeeded" {
			continue
		}
		protocol := strings.ToLower(strings.TrimSpace(deployment.API.Protocol))
		if protocol != "" && protocol != "openai-chat" && !strings.HasPrefix(protocol, "openai") {
			continue
		}
		baseURL, err := NormalizeBaseURL(deployment.API.BaseURL)
		if err != nil {
			continue
		}
		model := strings.TrimSpace(deployment.ModelID)
		if model == "" {
			model = strings.TrimSpace(deployment.API.ModelID)
		}
		if model == "" {
			continue
		}
		id := firstNonEmpty(deployment.ID, deployment.Key, model)
		name := firstNonEmpty(strings.TrimSpace(deployment.Name), model)
		providers = append(providers, Provider{
			ID:            "lazycat:" + id,
			Name:          name,
			Type:          "lazycat",
			BaseURL:       baseURL,
			Model:         model,
			Models:        []string{model},
			APIKey:        strings.TrimSpace(deployment.API.APIKey),
			Source:        "lazycat",
			PackageID:     strings.TrimSpace(deployment.PackageID),
			RuntimeStatus: strings.TrimSpace(deployment.RuntimeStatus),
		})
	}
	return providers, nil
}

// SelectPreferredLazycatProvider applies the default package/model preference order.
func SelectPreferredLazycatProvider(providers []Provider) *Provider {
	if len(providers) == 0 {
		return nil
	}
	for _, packageID := range []string{"cloud.lazycat.aipod.qwen38-27b"} {
		for i := range providers {
			if providers[i].PackageID == packageID {
				return &providers[i]
			}
		}
	}
	for _, modelID := range []string{"qwen-3.8-27b-awq"} {
		for i := range providers {
			if providers[i].Model == modelID {
				return &providers[i]
			}
		}
	}
	return &providers[0]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
