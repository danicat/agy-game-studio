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
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	maxCaptureBytes = 200 * 1024 * 1024
	maxCaptureDirs  = 30
)

var (
	captureIDRegex       = regexp.MustCompile(`^[0-9a-f]{32}$`)
	captureFilenameRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-]+\.(png|mp4|gif|jpg|jpeg|webp)$`)
)

// SaveCaptureOutput describes the persisted capture file and its MCP resource URI.
type SaveCaptureOutput struct {
	CaptureID    string `json:"captureId"`
	Filename     string `json:"filename"`
	MimeType     string `json:"mimeType"`
	ResourceURI  string `json:"resourceUri"`
	FilePath     string `json:"filePath"`
	BytesWritten int    `json:"bytesWritten"`
}

func mimeForFilename(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".png":
		return "image/png"
	case ".mp4":
		return "video/mp4"
	case ".gif":
		return "image/gif"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// SaveCaptureBytes persists raw decoded image or video bytes atomically into dataDir/captures/<id>/<filename>.
func (s *Service) SaveCaptureBytes(filename, mimeType string, decoded []byte) (SaveCaptureOutput, error) {
	cleanName := strings.TrimSpace(filename)
	if !captureFilenameRegex.MatchString(cleanName) {
		return SaveCaptureOutput{}, fmt.Errorf("invalid capture filename %q: must match %s", cleanName, captureFilenameRegex.String())
	}
	if len(decoded) == 0 {
		return SaveCaptureOutput{}, fmt.Errorf("capture image payload is empty")
	}
	if len(decoded) > maxCaptureBytes {
		return SaveCaptureOutput{}, fmt.Errorf("capture payload size (%d bytes) exceeds %d byte limit", len(decoded), maxCaptureBytes)
	}

	resolvedMime := strings.TrimSpace(mimeType)
	if resolvedMime == "" {
		resolvedMime = mimeForFilename(cleanName)
	}

	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return SaveCaptureOutput{}, fmt.Errorf("generate captureId: %w", err)
	}
	captureID := hex.EncodeToString(idBytes[:])

	capturesRoot := filepath.Join(s.dataDir, "captures")
	captureDir := filepath.Join(capturesRoot, captureID)
	if err := os.MkdirAll(captureDir, 0o700); err != nil {
		return SaveCaptureOutput{}, fmt.Errorf("create capture dir %q: %w", captureDir, err)
	}

	filePath := filepath.Join(captureDir, cleanName)
	if err := os.WriteFile(filePath, decoded, 0o600); err != nil {
		return SaveCaptureOutput{}, fmt.Errorf("write capture file %q: %w", filePath, err)
	}

	pruneCaptureDirs(capturesRoot, maxCaptureDirs)

	return SaveCaptureOutput{
		CaptureID:    captureID,
		Filename:     cleanName,
		MimeType:     resolvedMime,
		ResourceURI:  fmt.Sprintf("playtest://captures/%s/%s", captureID, cleanName),
		FilePath:     filePath,
		BytesWritten: len(decoded),
	}, nil
}

// ReadCapture loads a previously saved capture image by captureID and filename.
func (s *Service) ReadCapture(captureID, filename string) ([]byte, string, error) {
	id := strings.TrimSpace(captureID)
	name := strings.TrimSpace(filename)
	if !captureIDRegex.MatchString(id) || !captureFilenameRegex.MatchString(name) {
		return nil, "", os.ErrNotExist
	}

	filePath := filepath.Join(s.dataDir, "captures", id, name)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, "", err
	}
	return data, mimeForFilename(name), nil
}

func pruneCaptureDirs(capturesRoot string, keep int) {
	entries, err := os.ReadDir(capturesRoot)
	if err != nil || len(entries) <= keep {
		return
	}

	type dirAge struct {
		path    string
		modNano int64
	}
	var dirs []dirAge
	for _, entry := range entries {
		if !entry.IsDir() || !captureIDRegex.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		dirs = append(dirs, dirAge{
			path:    filepath.Join(capturesRoot, entry.Name()),
			modNano: info.ModTime().UnixNano(),
		})
	}
	if len(dirs) <= keep {
		return
	}
	sort.Slice(dirs, func(i, j int) bool {
		return dirs[i].modNano < dirs[j].modNano
	})
	for i := 0; i < len(dirs)-keep; i++ {
		_ = os.RemoveAll(dirs[i].path)
	}
}
