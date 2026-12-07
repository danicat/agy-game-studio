// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package media implements Google Gen AI image and music generation tools for
// Nano Banana and Lyria models using both Interactions and Models APIs.
package media

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"cloud.google.com/go/auth"
	"cloud.google.com/go/auth/credentials"
	"github.com/danicat/agy-game-studio/mcp/pathjail"
	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/apierrors"
	"google.golang.org/genai/interactions/models/interactions"
)

const authRemediationMessage = `Authentication guidance:
  Option 1: Configure in Game Studio Settings -> MCP Server (Google Cloud Project, Region, or Gemini API Key) and click Reload MCP Server.
  Option 2: Vertex AI / Gemini Enterprise (Application Default Credentials):
    gcloud auth application-default login
    export GOOGLE_CLOUD_PROJECT="your-gcp-project-id"
    export GOOGLE_CLOUD_LOCATION="global"
    export GOOGLE_GENAI_USE_ENTERPRISE="true"
  Option 3: Gemini Developer API (API Key):
    export GEMINI_API_KEY="your-api-key"
CRITICAL FOR AGENTS: Fail fast. Do NOT attempt unauthorized workarounds, fallback media generators, or procedural placeholder files. Stop immediately, report this exact authentication error to the user, and ask them to configure credentials.`

var supportedImageMIMETypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".heic": "image/heic",
	".heif": "image/heif",
}

// AuthOptions configures Vertex AI / Gemini Enterprise or Gemini Developer API authentication.
// Settings-backed overrides (AuthMode, Project, Location, APIKey) are injected strictly by the
// trusted server layer from Playtest settings and are never model-overridable tool inputs.
type AuthOptions struct {
	Enterprise bool
	AuthMode   string
	Project    string
	Location   string
	APIKey     string
}

type inputImageData struct {
	mimeType string
	data     []byte
}

func isTruthyEnv(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// AuthStatus describes read-only runtime AI credential status resolved through the exact same
// path as NewClient (never returning secret API key values).
type AuthStatus struct {
	Mode       string
	Configured bool
	Detail     string
}

type resolvedAuth struct {
	useEnterprise bool
	forcedAPIKey  bool
	fromSettings  bool
	apiKey        string
	project       string
	location      string
	creds         *auth.Credentials
	err           error
}

func resolveVertexAuth(ctx context.Context, configuredProject, location string, fromSettings bool) resolvedAuth {
	creds, err := credentials.DetectDefault(&credentials.DetectOptions{
		Scopes: []string{"https://www.googleapis.com/auth/cloud-platform"},
	})
	if err != nil {
		return resolvedAuth{
			useEnterprise: true,
			fromSettings:  fromSettings,
			project:       configuredProject,
			location:      location,
			err:           fmt.Errorf("failed to load Google Cloud Application Default Credentials for Vertex AI / Gemini Enterprise: %w\n\n%s", err, authRemediationMessage),
		}
	}
	project := configuredProject
	if project == "" {
		if adcProject, projErr := creds.ProjectID(ctx); projErr == nil && strings.TrimSpace(adcProject) != "" {
			project = strings.TrimSpace(adcProject)
		} else if quotaProject, quotaErr := creds.QuotaProjectID(ctx); quotaErr == nil && strings.TrimSpace(quotaProject) != "" {
			project = strings.TrimSpace(quotaProject)
		}
	}
	if project == "" {
		return resolvedAuth{
			useEnterprise: true,
			fromSettings:  fromSettings,
			location:      location,
			creds:         creds,
			err:           fmt.Errorf("no GCP Project ID found for Vertex AI / Gemini Enterprise (set Google Cloud Project in Settings -> MCP Server, export GOOGLE_CLOUD_PROJECT, or configure gcloud ADC quota project)\n\n%s", authRemediationMessage),
		}
	}
	return resolvedAuth{
		useEnterprise: true,
		fromSettings:  fromSettings,
		project:       project,
		location:      location,
		creds:         creds,
	}
}

func resolveRuntimeAuth(ctx context.Context, opts AuthOptions) resolvedAuth {
	authMode := strings.ToLower(strings.TrimSpace(opts.AuthMode))
	cfgAPIKey := strings.TrimSpace(opts.APIKey)
	envAPIKey := firstNonEmpty(os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY"))
	apiKey := firstNonEmpty(cfgAPIKey, envAPIKey)
	apiKeyFromSettings := cfgAPIKey != ""

	cfgProject := strings.TrimSpace(opts.Project)
	envProject := firstNonEmpty(os.Getenv("GOOGLE_CLOUD_PROJECT"), os.Getenv("GCP_PROJECT"))
	configuredProject := firstNonEmpty(cfgProject, envProject)

	cfgLocation := strings.TrimSpace(opts.Location)
	envLocation := firstNonEmpty(os.Getenv("GOOGLE_CLOUD_LOCATION"), os.Getenv("GOOGLE_CLOUD_REGION"))
	location := firstNonEmpty(cfgLocation, envLocation, "global")

	vertexFromSettings := cfgProject != "" || cfgLocation != "" || authMode == "vertex"

	if opts.Enterprise || authMode == "vertex" {
		return resolveVertexAuth(ctx, configuredProject, location, vertexFromSettings)
	}

	if authMode == "apikey" {
		if apiKey != "" {
			return resolvedAuth{
				apiKey:       apiKey,
				fromSettings: apiKeyFromSettings,
			}
		}
		return resolvedAuth{
			forcedAPIKey: true,
			fromSettings: true,
			err:          fmt.Errorf("API Key mode is selected in Game Studio Settings, but no Gemini API key is configured\n\n%s", authRemediationMessage),
		}
	}

	envEnterprise := isTruthyEnv(os.Getenv("GOOGLE_GENAI_USE_ENTERPRISE"))
	envVertex := isTruthyEnv(os.Getenv("GOOGLE_GENAI_USE_VERTEXAI"))

	explicitEnterprise := envEnterprise ||
		envVertex ||
		(cfgProject != "" && cfgAPIKey == "") ||
		(apiKey == "" && configuredProject != "")

	if explicitEnterprise {
		return resolveVertexAuth(ctx, configuredProject, location, vertexFromSettings)
	}

	if apiKey != "" {
		return resolvedAuth{
			apiKey:       apiKey,
			fromSettings: apiKeyFromSettings,
		}
	}

	// Auto-detect gcloud Application Default Credentials when launched from a GUI app
	// without GOOGLE_GENAI_USE_ENTERPRISE or GOOGLE_CLOUD_PROJECT in process env.
	if creds, err := credentials.DetectDefault(&credentials.DetectOptions{
		Scopes: []string{"https://www.googleapis.com/auth/cloud-platform"},
	}); err == nil && creds != nil {
		project := ""
		if adcProject, projErr := creds.ProjectID(ctx); projErr == nil && strings.TrimSpace(adcProject) != "" {
			project = strings.TrimSpace(adcProject)
		} else if quotaProject, quotaErr := creds.QuotaProjectID(ctx); quotaErr == nil && strings.TrimSpace(quotaProject) != "" {
			project = strings.TrimSpace(quotaProject)
		}
		if project != "" {
			return resolvedAuth{
				useEnterprise: true,
				fromSettings:  cfgLocation != "",
				project:       project,
				location:      location,
				creds:         creds,
			}
		}
	}

	return resolvedAuth{
		err: fmt.Errorf("GEMINI_API_KEY is not set and Vertex AI / Gemini Enterprise credentials (GOOGLE_CLOUD_PROJECT / ADC) are not configured\n\n%s", authRemediationMessage),
	}
}

// InspectAuthStatus resolves read-only AI credential readiness from process env / ADC without exposing raw API keys.
func InspectAuthStatus(ctx context.Context) AuthStatus {
	return InspectAuthStatusWithOptions(ctx, AuthOptions{})
}

// InspectAuthStatusWithOptions resolves AI credential readiness using the exact same resolver as
// image_generate and music_generate (including Settings overrides) without exposing raw API keys.
func InspectAuthStatusWithOptions(ctx context.Context, opts AuthOptions) AuthStatus {
	res := resolveRuntimeAuth(ctx, opts)
	if res.useEnterprise {
		if res.err == nil && res.project != "" {
			source := "Using system environment or gcloud sign-in."
			if res.fromSettings {
				source = "Using Game Studio Settings."
			}
			return AuthStatus{
				Mode:       "Vertex AI",
				Configured: true,
				Detail:     fmt.Sprintf("Project %s (%s). %s", res.project, res.location, source),
			}
		}
		if res.creds != nil && res.project == "" {
			return AuthStatus{
				Mode:       "Missing project",
				Configured: false,
				Detail:     "Google Cloud sign-in found, but no project is set. Enter a Google Cloud project below.",
			}
		}
		return AuthStatus{
			Mode:       "Not signed in",
			Configured: false,
			Detail:     "Run gcloud auth application-default login for Vertex AI, or switch to API Key mode.",
		}
	}
	if res.err == nil && res.apiKey != "" {
		detail := "Using Gemini API key from your system environment."
		if res.fromSettings {
			detail = "Using Gemini API key from Game Studio Settings."
		}
		return AuthStatus{
			Mode:       "Gemini API key",
			Configured: true,
			Detail:     detail,
		}
	}
	if res.forcedAPIKey {
		return AuthStatus{
			Mode:       "Missing API key",
			Configured: false,
			Detail:     "API Key mode is selected, but no Gemini API key is set.",
		}
	}
	return AuthStatus{
		Mode:       "Offline only",
		Configured: false,
		Detail:     "Playtest works offline. Add a Google Cloud project or Gemini API key to generate AI art and music.",
	}
}

// NewClient initializes a Google Gen AI client using either Vertex AI / Gemini
// Enterprise Application Default Credentials (genai.BackendEnterprise) or a
// Gemini Developer API key (genai.BackendGeminiAPI), failing fast if missing.
func NewClient(ctx context.Context, opts AuthOptions) (*genai.Client, error) {
	res := resolveRuntimeAuth(ctx, opts)
	if res.err != nil {
		return nil, res.err
	}
	if res.useEnterprise {
		return genai.NewClient(ctx, &genai.ClientConfig{
			Backend:     genai.BackendEnterprise,
			Project:     res.project,
			Location:    res.location,
			Credentials: res.creds,
		})
	}
	return genai.NewClient(ctx, &genai.ClientConfig{
		Backend: genai.BackendGeminiAPI,
		APIKey:  res.apiKey,
	})
}

func normalizeAPIMode(mode string) (string, error) {
	trimmed := strings.TrimSpace(mode)
	if trimmed == "" {
		return "interactions", nil
	}
	switch trimmed {
	case "interactions", "models":
		return trimmed, nil
	default:
		return "", fmt.Errorf("unsupported apiMode %q (valid choices: interactions, models)", mode)
	}
}

func detectImageMIMEType(imgPath string) (string, error) {
	trimmed := strings.TrimSpace(imgPath)
	if trimmed == "" {
		return "", fmt.Errorf("input image path cannot be empty")
	}
	ext := strings.ToLower(filepath.Ext(trimmed))
	if mime, ok := supportedImageMIMETypes[ext]; ok {
		return mime, nil
	}
	if ext == "" {
		ext = "(none)"
	}
	return "", fmt.Errorf("unsupported input image format %q for %q (supported: .heic, .heif, .jpeg, .jpg, .png, .webp)", ext, imgPath)
}

func validateInputImagePaths(paths []string, maxCount int, maxLabel string) ([]string, error) {
	if len(paths) > maxCount {
		return nil, fmt.Errorf("maximum of %d %s allowed (got %d)", maxCount, maxLabel, len(paths))
	}
	mimes := make([]string, 0, len(paths))
	for _, p := range paths {
		mime, err := detectImageMIMEType(p)
		if err != nil {
			return nil, err
		}
		mimes = append(mimes, mime)
	}
	return mimes, nil
}

func loadInputImages(paths []string, mimes []string, baseDir string) ([]inputImageData, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	out := make([]inputImageData, 0, len(paths))
	for i, p := range paths {
		safePath, err := pathjail.ValidatePath(p, baseDir)
		if err != nil {
			return nil, fmt.Errorf("input image %q: %w", p, err)
		}
		raw, err := os.ReadFile(safePath)
		if err != nil {
			return nil, fmt.Errorf("read input image %q: %w", safePath, err)
		}
		out = append(out, inputImageData{
			mimeType: mimes[i],
			data:     raw,
		})
	}
	return out, nil
}

func buildInteractionsInput(prompt string, images []inputImageData, promptFirst bool) interactions.InteractionsInput {
	if len(images) == 0 {
		return interactions.NewInteractionsInput(prompt)
	}
	contents := make([]interactions.Content, 0, len(images)+1)
	if promptFirst {
		contents = append(contents, interactions.NewContent(interactions.TextContent{Text: prompt}))
	}
	for _, img := range images {
		b64 := base64.StdEncoding.EncodeToString(img.data)
		mime := interactions.ImageContentMimeType(img.mimeType)
		contents = append(contents, interactions.NewContent(interactions.ImageContent{
			Data:     &b64,
			MimeType: &mime,
		}))
	}
	if !promptFirst {
		contents = append(contents, interactions.NewContent(interactions.TextContent{Text: prompt}))
	}
	return interactions.NewInteractionsInput(contents)
}

func buildModelsContents(prompt string, images []inputImageData, promptFirst bool) []*genai.Content {
	parts := make([]*genai.Part, 0, len(images)+1)
	if promptFirst {
		parts = append(parts, genai.NewPartFromText(prompt))
	}
	for _, img := range images {
		parts = append(parts, genai.NewPartFromBytes(img.data, img.mimeType))
	}
	if !promptFirst {
		parts = append(parts, genai.NewPartFromText(prompt))
	}
	return []*genai.Content{genai.NewContentFromParts(parts, genai.RoleUser)}
}

func writeOutputFile(outPath string, data []byte, baseDir string) (string, error) {
	safePath, err := pathjail.ValidatePath(outPath, baseDir)
	if err != nil {
		return "", fmt.Errorf("output path %q: %w", outPath, err)
	}
	if dir := filepath.Dir(safePath); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create output directory %q: %w", dir, err)
		}
	}
	if err := os.WriteFile(safePath, data, 0o644); err != nil {
		return "", fmt.Errorf("write output file %q: %w", safePath, err)
	}
	return safePath, nil
}

func isAuthHTTPStatus(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden
}

func wrapAPIError(op, modelID string, err error) error {
	if err == nil {
		return nil
	}
	var gErr genai.APIError
	if errors.As(err, &gErr) {
		if isAuthHTTPStatus(gErr.Code) {
			return fmt.Errorf("API auth error %s with %s: %w\n\n%s", op, modelID, err, authRemediationMessage)
		}
		return fmt.Errorf("API error %s with %s: %w", op, modelID, err)
	}
	var gErrPtr *genai.APIError
	if errors.As(err, &gErrPtr) && gErrPtr != nil {
		if isAuthHTTPStatus(gErrPtr.Code) {
			return fmt.Errorf("API auth error %s with %s: %w\n\n%s", op, modelID, err, authRemediationMessage)
		}
		return fmt.Errorf("API error %s with %s: %w", op, modelID, err)
	}
	var intClientErr *apierrors.CreateInteractionClientError
	if errors.As(err, &intClientErr) && intClientErr != nil {
		if intClientErr.HTTPMeta.Response != nil && isAuthHTTPStatus(intClientErr.HTTPMeta.Response.StatusCode) {
			return fmt.Errorf("API auth error %s with %s: %w\n\n%s", op, modelID, err, authRemediationMessage)
		}
		return fmt.Errorf("API error %s with %s: %w", op, modelID, err)
	}
	var intServerErr *apierrors.CreateInteractionServerError
	if errors.As(err, &intServerErr) && intServerErr != nil {
		return fmt.Errorf("API error %s with %s: %w", op, modelID, err)
	}
	var intAPIErr *apierrors.APIError
	if errors.As(err, &intAPIErr) && intAPIErr != nil {
		if isAuthHTTPStatus(intAPIErr.StatusCode) {
			return fmt.Errorf("API auth error %s with %s: %w\n\n%s", op, modelID, err, authRemediationMessage)
		}
		return fmt.Errorf("API error %s with %s: %w", op, modelID, err)
	}
	return fmt.Errorf("error %s with %s: %w", op, modelID, err)
}

func checkInteractionResponse(inter *interactions.Interaction) error {
	if inter == nil {
		return fmt.Errorf("empty interaction response returned by API")
	}
	if len(inter.Errors) > 0 {
		msgs := make([]string, 0, len(inter.Errors))
		for _, e := range inter.Errors {
			code := ""
			if e.Code != nil {
				code = *e.Code
			}
			msg := ""
			if e.Message != nil {
				msg = *e.Message
			}
			if code != "" && msg != "" {
				msgs = append(msgs, fmt.Sprintf("%s: %s", code, msg))
			} else if msg != "" {
				msgs = append(msgs, msg)
			} else if code != "" {
				msgs = append(msgs, code)
			}
		}
		if len(msgs) > 0 {
			return fmt.Errorf("interaction failed (%s): %s", inter.Status, strings.Join(msgs, "; "))
		}
	}
	if inter.Status == interactions.InteractionStatusFailed {
		return fmt.Errorf("interaction failed with status %q", inter.Status)
	}
	return nil
}

func extractInteractionText(inter *interactions.Interaction) string {
	if inter == nil {
		return ""
	}
	if inter.OutputText != nil && strings.TrimSpace(*inter.OutputText) != "" {
		return *inter.OutputText
	}
	var parts []string
	for _, step := range inter.Steps {
		if step.Type != interactions.StepTypeModelOutput || step.ModelOutputStep == nil {
			continue
		}
		for _, block := range step.ModelOutputStep.Content {
			if block.Type == interactions.ContentTypeText && block.TextContent != nil && block.TextContent.Text != "" {
				parts = append(parts, block.TextContent.Text)
			}
		}
	}
	return strings.Join(parts, "\n")
}
