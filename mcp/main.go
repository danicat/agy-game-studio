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

package main

import (
	"context"
	"flag"
	"log"
	"os"

	"github.com/danicat/agy-game-studio/mcp/playtest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	dataDir := flag.String("data-dir", "", "Persistent plugin data directory for Playtest state, WASM cache, and captures")
	flag.Parse()

	playtestSvc, err := playtest.NewService(playtest.Config{
		DataDir:             *dataDir,
		AppHTMLOverridePath: os.Getenv("AGY_PLAYTEST_APP_HTML"),
	})
	if err != nil {
		log.Fatalf("initialize playtest service: %v", err)
	}
	defer func() {
		_ = playtestSvc.Close()
	}()

	server := NewServer(playtestSvc)
	if err := server.Run(context.Background(), &mcp.StdioTransport{MaxLineLength: -1}); err != nil {
		log.Fatalf("game-studio mcp server failed: %v", err)
	}
}
