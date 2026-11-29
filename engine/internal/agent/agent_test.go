package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEntitlementsFor(t *testing.T) {
	free := EntitlementsFor("free")
	if free.MaxBrands != 5 || free.AgentOnboarding || free.AgentTriage || free.VisualAI || !free.PHashVisual {
		t.Fatalf("unexpected free entitlements: %+v", free)
	}
	pro := EntitlementsFor("pro")
	if pro.MaxBrands != 25 || !pro.AgentOnboarding || !pro.AgentTriage || !pro.VisualAI {
		t.Fatalf("unexpected pro entitlements: %+v", pro)
	}
}

func TestOpenAICompatAndOpenCodeProviders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer public" {
			t.Fatalf("expected Bearer public header, got %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{
					"content": `{"suggested_keywords":["f3nri-login"],"exclusions":["fenrir"],"industry":"security","notes":"focus on auth"}`,
				},
			}},
		})
	}))
	defer srv.Close()

	c := NewClient(ProviderOpenCode, srv.URL, "", "", "")
	if c == nil || !c.Enabled() || c.ProviderName() != ProviderOpenCode {
		t.Fatalf("expected opencode client, got %+v", c)
	}
	sug, err := c.SuggestBrand(context.Background(), "f3nri", "f3nri.com", "f3nri", "security")
	if err != nil {
		t.Fatalf("SuggestBrand failed: %v", err)
	}
	if len(sug.SuggestedKeywords) != 1 || sug.SuggestedKeywords[0] != "f3nri-login" {
		t.Fatalf("unexpected suggestion: %+v", sug)
	}
}

func TestGeminiProviderAndVision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Fatalf("missing gemini key header")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{
						"text": `{"verdict":"phishing","impersonates":true,"visual_imitation":true,"visual_score_0_100":92,"confidence":0.95,"reasoning":"identical login card"}`,
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	imgA := filepath.Join(dir, "a.png")
	imgB := filepath.Join(dir, "b.png")
	_ = os.WriteFile(imgA, []byte("pngA"), 0o600)
	_ = os.WriteFile(imgB, []byte("pngB"), 0o600)

	c := NewClient(ProviderGemini, srv.URL, "gemini-2.5-flash", "gemini-2.5-flash", "test-key")
	if c == nil || c.ProviderName() != ProviderGemini {
		t.Fatalf("expected gemini client")
	}
	verdict, err := c.CompareScreenshots(context.Background(), "f3nri", "f3nri.com", "f3nri-login.com", imgA, imgB)
	if err != nil {
		t.Fatalf("CompareScreenshots failed: %v", err)
	}
	if !verdict.Impersonates || !verdict.VisualImitation || verdict.VisualScore0to100 != 92 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}

func TestCloudflareProviderAnalyzeCandidate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			t.Fatalf("expected Cloudflare bearer auth, got %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{
					"content": `{"verdict":"unrelated","impersonates":false,"confidence":0.95,"reasoning":"Russian real estate site unrelated to Turkish supermarket A101.","abuse_draft":""}`,
				},
			}},
		})
	}))
	defer srv.Close()

	c := NewClient(ProviderCloudflare, srv.URL, "", "", "cf-token")
	if c == nil || c.ProviderName() != ProviderCloudflare {
		t.Fatalf("expected cloudflare client, got %+v", c)
	}
	verdict, err := c.AnalyzeCandidate(context.Background(), CandidateAnalysisInput{
		BrandName:       "A101",
		BrandKeywords:   []string{"a101"},
		OfficialDomains: []string{"a101.com.tr"},
		CandidateDomain: "a101.ru",
		Title:           "Официальный сайт ГК А101",
	})
	if err != nil {
		t.Fatalf("AnalyzeCandidate failed: %v", err)
	}
	if verdict.Impersonates || verdict.Verdict != "unrelated" || verdict.Confidence < 0.9 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}
