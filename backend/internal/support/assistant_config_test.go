package support

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type assistantConfigMemoryStore struct {
	config storedAssistantConfig
	found  bool
}

func (s *assistantConfigMemoryStore) loadAssistantConfig(context.Context) (storedAssistantConfig, bool, error) {
	return s.config, s.found, nil
}

func (s *assistantConfigMemoryStore) saveAssistantConfig(_ context.Context, config storedAssistantConfig) error {
	s.config = config
	s.found = true
	return nil
}

type assistantTestEncryptor struct{}

func (assistantTestEncryptor) Encrypt(value string) (string, error) { return "encrypted:" + value, nil }
func (assistantTestEncryptor) Decrypt(value string) (string, error) {
	return strings.TrimPrefix(value, "encrypted:"), nil
}

func TestNormalizeAssistantBaseURL(t *testing.T) {
	for _, tc := range []struct {
		input, base, endpoint string
	}{
		{"https://ai.example/", "https://ai.example", "https://ai.example/v1/chat/completions"},
		{"https://ai.example/v1/", "https://ai.example/v1", "https://ai.example/v1/chat/completions"},
		{"https://ai.example/v1/chat/completions", "https://ai.example/v1", "https://ai.example/v1/chat/completions"},
	} {
		base, endpoint, err := normalizeAssistantBaseURL(tc.input)
		if err != nil || base != tc.base || endpoint != tc.endpoint {
			t.Errorf("normalize(%q)=(%q,%q,%v), want (%q,%q)", tc.input, base, endpoint, err, tc.base, tc.endpoint)
		}
	}
	for _, input := range []string{
		"http://ai.example", "https://127.0.0.1/v1", "http://169.254.169.254/latest", "https://user:pass@ai.example",
		"https://ai.example/v1?token=secret", "https://ai.example/v1#fragment", "file:///etc/passwd",
	} {
		if _, _, err := normalizeAssistantBaseURL(input); err == nil {
			t.Errorf("normalize(%q) unexpectedly succeeded", input)
		}
	}
}

func TestAssistantConfigSaveEncryptsKeyAndNeverReturnsIt(t *testing.T) {
	store := &assistantConfigMemoryStore{}
	h := &Handler{aiConfigStore: store, encryptor: assistantTestEncryptor{}}
	r := gin.New()
	r.GET("/config", h.AIConfig)
	r.PUT("/config", h.UpdateAIConfig)

	request := httptest.NewRequest(http.MethodPut, "/config", strings.NewReader(`{"base_url":"https://ai.xnkaixin.eu.cc/","api_key":"sk-private-test","model":"gpt-6.1-terra","reasoning_effort":"medium"}`))
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("save status=%d body=%s", response.Code, response.Body.String())
	}
	if store.config.APIKeyEncrypted != "encrypted:sk-private-test" {
		t.Fatalf("API key was not encrypted before storage: %q", store.config.APIKeyEncrypted)
	}
	if strings.Contains(response.Body.String(), "sk-private-test") || strings.Contains(response.Body.String(), "encrypted:") {
		t.Fatalf("API key leaked in save response: %s", response.Body.String())
	}

	response = httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/config", nil))
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "sk-private-test") || strings.Contains(response.Body.String(), "encrypted:") {
		t.Fatalf("API key leaked in read response: status=%d body=%s", response.Code, response.Body.String())
	}
	var payload struct {
		Data struct {
			BaseURL          string `json:"base_url"`
			Model            string `json:"model"`
			ReasoningEffort  string `json:"reasoning_effort"`
			APIKeyConfigured bool   `json:"api_key_configured"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.BaseURL != "https://ai.xnkaixin.eu.cc" || payload.Data.Model != "gpt-6.1-terra" || payload.Data.ReasoningEffort != "medium" || !payload.Data.APIKeyConfigured {
		t.Fatalf("unexpected config readback: %+v", payload.Data)
	}
}

func TestAssistantConfigBlankKeyPreservesEncryptedValue(t *testing.T) {
	store := &assistantConfigMemoryStore{found: true, config: storedAssistantConfig{
		BaseURL: "https://ai.xnkaixin.eu.cc", Model: "gpt-6.1-terra", ReasoningEffort: "medium", APIKeyEncrypted: "encrypted:existing-key",
	}}
	h := &Handler{aiConfigStore: store, encryptor: assistantTestEncryptor{}}
	r := gin.New()
	r.PUT("/config", h.UpdateAIConfig)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/config", strings.NewReader(`{"base_url":"https://ai.xnkaixin.eu.cc","model":"gpt-6.1-terra","reasoning_effort":"high"}`)))
	if response.Code != http.StatusOK || store.config.APIKeyEncrypted != "encrypted:existing-key" || store.config.ReasoningEffort != "high" {
		t.Fatalf("blank key should preserve ciphertext: status=%d config=%+v body=%s", response.Code, store.config, response.Body.String())
	}
}

func TestAssistantConfigEndpointChangeCannotReuseKeyAndClearDisablesFallback(t *testing.T) {
	store := &assistantConfigMemoryStore{found: true, config: storedAssistantConfig{
		BaseURL: "https://ai.example", Model: "gpt-6.1-terra", APIKeyEncrypted: "encrypted:existing-key",
	}}
	h := &Handler{aiConfigStore: store, encryptor: assistantTestEncryptor{}, ai: newAssistant("https://ai.example/v1/chat/completions", "env-key", "old-model", "", false)}
	r := gin.New()
	r.PUT("/config", h.UpdateAIConfig)
	put := func(body string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/config", strings.NewReader(body)))
		return w.Code
	}
	if status := put(`{"base_url":"https://other.example","model":"gpt-6.1-terra","reasoning_effort":"low"}`); status != http.StatusBadRequest {
		t.Fatalf("switch without replacement key: status=%d", status)
	}
	if a := h.currentAssistant(context.Background()); a == nil || a.endpoint != "https://ai.example/v1/chat/completions" || a.key != "existing-key" {
		t.Fatal("previous config was changed by rejected update")
	}
	if status := put(`{"base_url":"https://other.example","model":"gpt-6.1-terra","clear_api_key":true}`); status != http.StatusOK {
		t.Fatalf("clear API key: status=%d", status)
	}
	if a := h.currentAssistant(context.Background()); a != nil {
		t.Fatal("explicit removal must disable the assistant, not restore environment credentials")
	}
}

func TestAssistantConfigRejectsUnsupportedEffort(t *testing.T) {
	store := &assistantConfigMemoryStore{found: true, config: storedAssistantConfig{APIKeyEncrypted: "encrypted:existing-key"}}
	h := &Handler{aiConfigStore: store, encryptor: assistantTestEncryptor{}}
	r := gin.New()
	r.PUT("/config", h.UpdateAIConfig)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/config", strings.NewReader(`{"base_url":"https://ai.xnkaixin.eu.cc","model":"gpt-6.1-terra","reasoning_effort":"unlimited"}`)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported reasoning effort status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestAssistantReplySendsConfiguredReasoningEffort(t *testing.T) {
	var got struct {
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request path/auth: %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"你好"}}]}`))
	}))
	defer server.Close()
	a := &assistant{endpoint: server.URL + "/v1/chat/completions", key: "test-key", model: "other-model", reasoningEffort: "high", client: server.Client()}
	if answer := a.reply(context.Background(), []turn{{Role: "user", Content: "你好"}}); answer != "你好" {
		t.Fatalf("reply=%q", answer)
	}
	if got.Model != "other-model" || got.ReasoningEffort != "high" {
		t.Fatalf("request omitted configured model/effort: %+v", got)
	}
}

func TestAssistantTerraUsesResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request path or missing authorization: %s", r.URL.Path)
		}
		var got struct {
			Model        string `json:"model"`
			Instructions string `json:"instructions"`
			Input        []turn `json:"input"`
			Store        *bool  `json:"store"`
			Reasoning    struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.Model != "gpt-6.1-terra" || got.Reasoning.Effort != "high" || got.Store == nil || *got.Store || got.Instructions != publicKnowledge || len(got.Input) != 1 || got.Input[0] != (turn{Role: "user", Content: "你好"}) {
			t.Errorf("unexpected Responses request: %+v, %v", got, err)
		}
		_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"不应显示"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"你好"},{"type":"output_text","text":"，请问有什么可以帮你？"}]}]}`))
	}))
	defer server.Close()
	a := &assistant{endpoint: server.URL + "/v1/chat/completions", key: "test-key", model: "gpt-6.1-terra", reasoningEffort: "high", client: server.Client()}
	if answer := a.reply(context.Background(), []turn{{Role: "user", Content: "你好"}}); answer != "你好，请问有什么可以帮你？" {
		t.Fatalf("reply=%q", answer)
	}
}
