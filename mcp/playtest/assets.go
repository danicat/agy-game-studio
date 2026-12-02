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

package playtest

import (
	_ "embed"
	"fmt"
	"os"
	"strings"
)

//go:embed assets/app.html
var embeddedAppHTML string

//go:embed assets/runner.html
var embeddedRunnerHTML string

// RunnerHTMLTemplate returns the compiled Vite single-file runner trampoline HTML template.
func RunnerHTMLTemplate() (string, error) {
	if strings.TrimSpace(embeddedRunnerHTML) == "" {
		return "", fmt.Errorf("embedded playtest runner.html is empty")
	}
	return embeddedRunnerHTML, nil
}

// AppHTML returns the self-contained MCP App HTML document.
// If AppHTMLOverridePath is configured (via AGY_PLAYTEST_APP_HTML), it reads live from disk.
func (s *Service) AppHTML() (string, error) {
	if s.appHTMLOverridePath != "" {
		raw, err := os.ReadFile(s.appHTMLOverridePath)
		if err != nil {
			return "", fmt.Errorf("read AGY_PLAYTEST_APP_HTML %q: %w", s.appHTMLOverridePath, err)
		}
		html := strings.TrimSpace(string(raw))
		if html == "" {
			return "", fmt.Errorf("AGY_PLAYTEST_APP_HTML %q is empty", s.appHTMLOverridePath)
		}
		return string(raw), nil
	}
	if strings.TrimSpace(embeddedAppHTML) == "" {
		return "", fmt.Errorf("embedded playtest app.html is empty")
	}
	return embeddedAppHTML, nil
}
