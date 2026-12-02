# Helper Scripts

This folder contains environment check and release installer scripts for this repository.

## `check_env.sh`

Checks that your local machine has the tools needed to build Ebitengine WASM games, compile the Go MCP server, and run Game Dev Studio:

```bash
./scripts/check_env.sh
./scripts/check_env.sh --help
```

* **Required**: `go` (1.26+), `wasm_exec.js` (in `GOROOT`), and `node`.
* **Recommended (optional)**: [`godoctor`](https://github.com/danicat/godoctor) and [`kungfu`](https://github.com/danicat/kungfu).
* **Gemini / Vertex AI Auth (optional)**: Checks whether credentials are configured for the `image_generate` (Nano Banana) and `music_generate` (Lyria) MCP tools, either via Vertex AI / Gemini Enterprise (`GOOGLE_GENAI_USE_ENTERPRISE` or `GOOGLE_GENAI_USE_VERTEXAI` with `GOOGLE_CLOUD_PROJECT`) or via Gemini Developer API (`GEMINI_API_KEY` or `GOOGLE_API_KEY`). Optional checks emit `WARN` rather than `FAIL`, so `./scripts/check_env.sh` still exits `0` when all required tools pass.

## `install.sh`

Downloads a prebuilt `agy-game-studio` release archive from GitHub Releases (macOS or Linux, `arm64` or `amd64`), verifies its SHA-256 checksum against `checksums.txt`, and installs the plugin with the compiled `bin/agy-game-studio-mcp` binary into `~/.gemini/config/plugins/agy-game-studio`:

```bash
./scripts/install.sh
./scripts/install.sh --version v0.6.0 --dir ~/.gemini/config/plugins/agy-game-studio
./scripts/install.sh --help
```
