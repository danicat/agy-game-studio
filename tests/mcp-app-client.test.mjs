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

import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const repoRoot = path.resolve(__dirname, '..');

test('Single-file MCP App and runner HTML bundles meet Antigravity CSP constraints', () => {
  const appHtmlPath = path.join(repoRoot, 'mcp', 'playtest', 'assets', 'app.html');
  assert.ok(fs.existsSync(appHtmlPath), `Expected singlefile bundle at ${appHtmlPath}`);

  const stat = fs.statSync(appHtmlPath);
  assert.ok(stat.size > 10_000, `Expected real bundled app.html, got ${stat.size} bytes`);
  assert.ok(stat.size < 2 * 1024 * 1024, `Expected app.html < 2 MiB, got ${stat.size} bytes`);

  const html = fs.readFileSync(appHtmlPath, 'utf-8');
  assert.doesNotMatch(html, /<script[^>]+src=["']\//i, 'Must not reference external root scripts');
  assert.doesNotMatch(html, /<link[^>]+rel=["']stylesheet["'][^>]+href=["']\//i, 'Must not reference external root CSS');
  assert.doesNotMatch(html, /\/preload\.js/i, 'Must not reference legacy sidecar /preload.js');
  assert.match(html, /Game Studio/, 'Expected Game Studio title in bundled HTML');

  const runnerHtmlPath = path.join(repoRoot, 'mcp', 'playtest', 'assets', 'runner.html');
  assert.ok(fs.existsSync(runnerHtmlPath), `Expected singlefile runner bundle at ${runnerHtmlPath}`);
  const runnerHtml = fs.readFileSync(runnerHtmlPath, 'utf-8');
  assert.match(runnerHtml, /__RUNNER_CFG_JSON__/, 'Runner bundle must preserve config placeholder');
  assert.match(runnerHtml, /<!-- __WASM_EXEC_SCRIPT__ -->/, 'Runner bundle must preserve wasm_exec placeholder');
  assert.doesNotMatch(runnerHtml, /<script[^>]+src=["']\//i, 'Runner bundle must inline all JS');
});

test('Playtest MCP config uses prebuilt binary with PLUGIN_ROOT and PLUGIN_DATA', () => {
  const mcpConfigPath = path.join(repoRoot, 'mcp_config.json');
  const raw = JSON.parse(fs.readFileSync(mcpConfigPath, 'utf-8'));
  const srv = raw?.mcpServers?.['game-studio'];
  assert.ok(srv, 'Expected mcpServers.game-studio entry');
  assert.equal(srv.command, 'env');
  assert.deepEqual(srv.args, [
    '${PLUGIN_ROOT}/bin/agy-game-studio-mcp',
    '--data-dir=${PLUGIN_DATA}',
  ]);

  const binPath = path.join(repoRoot, 'bin', 'agy-game-studio-mcp');
  assert.ok(fs.existsSync(binPath), 'Expected bin/agy-game-studio-mcp binary');
  const mode = fs.statSync(binPath).mode;
  assert.ok((mode & 0o111) !== 0, 'Expected bin/agy-game-studio-mcp to be executable');
});

test('Host capability derivation preserves full McpUiHostCapabilities and display modes', async () => {
  const { deriveHostCapabilities } = await import('../src/utils/mcpApp.ts');

  const disconnected = deriveHostCapabilities(false);
  assert.equal(disconnected.connected, false);
  assert.equal(disconnected.canMessage, false);
  assert.equal(disconnected.canMessageImage, false);
  assert.equal(disconnected.canUpdateModelContext, false);
  assert.equal(disconnected.canUpdateModelContextResourceLink, false);
  assert.equal(disconnected.canCallServerTools, false);
  assert.equal(disconnected.canReadServerResources, false);
  assert.equal(disconnected.canOpenLinks, false);
  assert.equal(disconnected.canDownloadFile, false);
  assert.equal(disconnected.canLog, false);
  assert.equal(disconnected.canFullscreen, false);

  const fullHost = deriveHostCapabilities(
    true,
    {
      message: { text: {}, image: {} },
      updateModelContext: { text: {}, resourceLink: {} },
      serverTools: {},
      serverResources: {},
      downloadFile: {},
      logging: {},
      openLinks: {},
    },
    {
      displayMode: 'inline',
      availableDisplayModes: ['inline', 'fullscreen'],
    }
  );
  assert.equal(fullHost.connected, true);
  assert.equal(fullHost.canMessage, true);
  assert.equal(fullHost.canMessageImage, true);
  assert.equal(fullHost.canUpdateModelContext, true);
  assert.equal(fullHost.canUpdateModelContextResourceLink, true);
  assert.equal(fullHost.canCallServerTools, true);
  assert.equal(fullHost.canReadServerResources, true);
  assert.equal(fullHost.canOpenLinks, true);
  assert.equal(fullHost.canDownloadFile, true);
  assert.equal(fullHost.canLog, true);
  assert.equal(fullHost.canFullscreen, true);
  assert.ok(fullHost.raw?.downloadFile, 'Must preserve raw McpUiHostCapabilities');

  const textOnlySidePane = deriveHostCapabilities(
    true,
    {
      message: { text: {} },
      updateModelContext: { text: {} },
      serverTools: {},
    },
    {
      displayMode: 'inline',
      availableDisplayModes: ['inline'],
    }
  );
  assert.equal(textOnlySidePane.canMessage, true);
  assert.equal(textOnlySidePane.canMessageImage, false);
  assert.equal(textOnlySidePane.canUpdateModelContext, true);
  assert.equal(textOnlySidePane.canUpdateModelContextResourceLink, false);
  assert.equal(textOnlySidePane.canDownloadFile, false);
  assert.equal(textOnlySidePane.canFullscreen, false);
});

test('RpcConcurrencyQueue caps concurrent RPCs at 3, drops aborted waiters, and holds in-flight slots until settlement', async () => {
  const { RpcConcurrencyQueue } = await import('../src/utils/mcpApp.ts');
  const queue = new RpcConcurrencyQueue(3);

  let maxObserved = 0;
  let active = 0;
  const resolvers = [];
  const makeTask = (label) => () =>
    new Promise((resolve) => {
      active++;
      maxObserved = Math.max(maxObserved, active);
      resolvers.push(() => {
        active--;
        resolve(label);
      });
    });

  // Start 3 tasks (saturates queue)
  const p1 = queue.run(makeTask('t1'));
  const p2 = queue.run(makeTask('t2'));
  const p3 = queue.run(makeTask('t3'));
  assert.equal(queue.activeCount, 3);
  assert.equal(queue.pendingCount, 0);

  // Queue a 4th task with AbortController and abort it while still queued
  const acQueued = new AbortController();
  const p4 = queue.run(makeTask('t4-aborted'), acQueued.signal);
  assert.equal(queue.pendingCount, 1);
  acQueued.abort(new Error('cancelled while queued'));
  await assert.rejects(p4, /cancelled while queued/);
  assert.equal(queue.pendingCount, 0);

  // Queue a 5th task that will run once a slot frees
  const p5 = queue.run(makeTask('t5'));
  assert.equal(queue.pendingCount, 1);

  // Pre-aborted signal rejects immediately without queueing
  const acPre = new AbortController();
  acPre.abort(new Error('already aborted'));
  await assert.rejects(queue.run(makeTask('t6-pre'), acPre.signal), /already aborted/);

  // Complete first task -> t5 enters slot 3
  resolvers.shift()();
  assert.equal(await p1, 't1');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(maxObserved, 3, 'Must never exceed maxConcurrent=3');
  assert.equal(queue.activeCount, 3);

  // Drain remaining 3 tasks
  while (resolvers.length > 0) {
    resolvers.shift()();
  }
  const rest = await Promise.all([p2, p3, p5]);
  assert.deepEqual(rest, ['t2', 't3', 't5']);
  assert.equal(queue.activeCount, 0);
  assert.equal(queue.pendingCount, 0);
});

test('Runner bootstrap config requires wasmToken for non-demo launch and attaches X-Playtest-Token header', async () => {
  const { parseRunnerBootstrapConfig, buildWasmFetchInit } = await import('../src/runner/types.ts');

  assert.throws(
    () =>
      parseRunnerBootstrapConfig(
        JSON.stringify({
          runnerId: 1,
          demoMode: false,
          wasmBinaryUrl: '/playtest/wasm?buildId=abc',
        })
      ),
    /missing wasmToken/
  );

  const valid = parseRunnerBootstrapConfig(
    JSON.stringify({
      runnerId: 2,
      demoMode: false,
      wasmBinaryUrl: '/playtest/wasm?buildId=abc',
      wasmToken: 'tok-123',
      captureIntervalMs: 16,
      dvrDurationSec: 60,
      initialMuted: true,
    })
  );
  const fetchInit = buildWasmFetchInit(valid);
  assert.equal(fetchInit.cache, 'no-store');
  assert.deepEqual(fetchInit.headers, { 'X-Playtest-Token': 'tok-123' });

  const demo = parseRunnerBootstrapConfig(
    JSON.stringify({ runnerId: 1, demoMode: true, wasmBinaryUrl: '' })
  );
  assert.equal(demo.demoMode, true);
});

test('computeBlitDestRect preserves aspect ratio when fitting resized viewports into locked DVR encoder dimensions', async () => {
  const { computeBlitDestRect } = await import('../src/runner/types.ts');

  assert.deepEqual(computeBlitDestRect(640, 360, 640, 360), { dx: 0, dy: 0, dw: 640, dh: 360 });
  assert.deepEqual(computeBlitDestRect(640, 320, 640, 360), { dx: 0, dy: 20, dw: 640, dh: 320 });
  assert.deepEqual(computeBlitDestRect(320, 180, 640, 360), { dx: 0, dy: 0, dw: 640, dh: 360 });
});

test('uploadCaptureToUrl streams binary MP4 and base64 PNG with X-Playtest-Token header auth and fails fast on HTTP errors', async () => {
  const {
    uploadCaptureToUrl,
    setCaptureUploadConfig,
    clearCaptureUploadConfig,
    saveCapture,
  } = await import('../src/utils/api.ts');

  clearCaptureUploadConfig();
  await assert.rejects(
    saveCapture({ filename: 'missing-url.png', captureBytes: new Uint8Array([1, 2, 3]) }),
    /Capture HTTP upload endpoint and token were not provided/
  );

  const received = [];
  const srv = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const url = new URL(req.url, 'http://127.0.0.1');
      const body = Buffer.concat(chunks);
      received.push({
        method: req.method,
        queryToken: url.searchParams.get('token'),
        headerToken: req.headers['x-playtest-token'],
        filename: url.searchParams.get('filename'),
        mode: url.searchParams.get('mode'),
        contentType: req.headers['content-type'],
        body,
      });
      if (req.headers['x-playtest-token'] !== 'secret-tok') {
        res.writeHead(403, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'invalid capture upload token' }));
        return;
      }
      if (url.searchParams.get('filename') === 'fail.mp4') {
        res.writeHead(413, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'payload too large' }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          captureId: '0123456789abcdef0123456789abcdef',
          filename: url.searchParams.get('filename'),
          mimeType: req.headers['content-type'],
          resourceUri: `playtest://captures/0123456789abcdef0123456789abcdef/${url.searchParams.get('filename')}`,
          filePath: `/tmp/${url.searchParams.get('filename')}`,
          bytesWritten: body.length,
        })
      );
    });
  });

  await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve));
  const addr = srv.address();
  const uploadUrl = `http://127.0.0.1:${addr.port}/playtest/captures`;

  try {
    const mp4Bytes = new Uint8Array([0x00, 0x00, 0x00, 0x18, 0x66, 0x74, 0x79, 0x70]);
    await assert.rejects(
      uploadCaptureToUrl(uploadUrl, { filename: 'no-tok.mp4', captureBytes: mp4Bytes }, ''),
      /Capture upload token is required/
    );

    const mp4Res = await uploadCaptureToUrl(
      uploadUrl,
      {
        filename: 'test-clip.mp4',
        captureBytes: mp4Bytes,
        mimeType: 'video/mp4',
      },
      'secret-tok'
    );
    assert.equal(mp4Res.mimeType, 'video/mp4');
    assert.equal(mp4Res.bytesWritten, mp4Bytes.length);
    assert.equal(received[0].queryToken, null, 'Token must never be sent in query string');
    assert.equal(received[0].headerToken, 'secret-tok');
    assert.equal(received[0].mode, null);
    assert.deepEqual(new Uint8Array(received[0].body), mp4Bytes);

    setCaptureUploadConfig(uploadUrl, 'secret-tok');
    const pngStub = Buffer.from('\x89PNG\r\n\x1a\nhi', 'binary');
    const pngRes = await saveCapture({
      filename: 'test-bug.png',
      imageDataUrl: `data:image/png;base64,${pngStub.toString('base64')}`,
    });
    assert.equal(pngRes.mimeType, 'image/png');
    assert.equal(received[1].queryToken, null);
    assert.equal(received[1].headerToken, 'secret-tok');
    assert.equal(received[1].mode, null);
    assert.deepEqual(received[1].body, pngStub);

    await assert.rejects(
      uploadCaptureToUrl(
        uploadUrl,
        {
          filename: 'fail.mp4',
          captureBytes: mp4Bytes,
          mimeType: 'video/mp4',
        },
        'secret-tok'
      ),
      /payload too large/
    );
  } finally {
    clearCaptureUploadConfig();
    await new Promise((resolve) => srv.close(resolve));
  }
});

test('WasmRunner origin validation strictly enforces event.origin === runnerOrigin and iframe source', async () => {
  const {
    normalizeRunnerOrigin,
    isTrustedRunnerMessageEvent,
  } = await import('../src/engine/WasmRunner.ts');

  const expected = normalizeRunnerOrigin('http://127.0.0.1:54321/playtest/runner?buildId=1');
  assert.equal(expected, 'http://127.0.0.1:54321');
  assert.throws(() => normalizeRunnerOrigin('javascript:alert(1)'), /Unsupported runner origin protocol/);

  const fakeWin = {};
  const otherWin = {};
  assert.equal(
    isTrustedRunnerMessageEvent({ origin: 'http://127.0.0.1:54321', source: fakeWin }, expected, fakeWin),
    true
  );
  assert.equal(
    isTrustedRunnerMessageEvent({ origin: 'http://127.0.0.1:9999', source: fakeWin }, expected, fakeWin),
    false
  );
  assert.equal(
    isTrustedRunnerMessageEvent({ origin: 'null', source: fakeWin }, expected, fakeWin),
    false
  );
  assert.equal(
    isTrustedRunnerMessageEvent({ origin: 'http://127.0.0.1:54321', source: otherWin }, expected, fakeWin),
    false
  );
  assert.equal(
    isTrustedRunnerMessageEvent({ origin: 'http://127.0.0.1:54321', source: fakeWin }, '', fakeWin),
    false
  );
});

test('formatCaptureMessage, formatBuildErrorMessage, and formatStudioErrorMessage emit canonical plain-text envelopes without Markdown syntax', async () => {
  const {
    formatCaptureMessage,
    formatBuildErrorMessage,
    formatStudioErrorMessage,
  } = await import('../src/utils/api.ts');
  const mp4Msg = formatCaptureMessage(
    {
      captureId: '0123456789abcdef0123456789abcdef',
      filename: 'playtest-clip-123.mp4',
      mimeType: 'video/mp4',
      resourceUri: 'playtest://captures/0123456789abcdef0123456789abcdef/playtest-clip-123.mp4',
      filePath: '/tmp/playtest-clip-123.mp4',
      bytesWritten: 1024,
    },
    {
      workspace: '/tmp/mygame',
      pkg: './cmd/game',
      resolution: '1280x720',
      frameOffset: '1800f @ 60fps (30.00s DVR + AAC audio -> live (0.0s))',
      note: 'player clips through wall',
      consoleLogs: ['[00:01.000] [LOG] Level 1 started'],
    }
  );
  assert.ok(mp4Msg.startsWith('[Game Studio · DVR MP4]\nplayer clips through wall\n\n'));
  assert.ok(mp4Msg.includes('File: /tmp/playtest-clip-123.mp4'));
  assert.ok(mp4Msg.includes('Resource: playtest://captures/0123456789abcdef0123456789abcdef/playtest-clip-123.mp4'));
  assert.ok(mp4Msg.includes('Target: 1280x720 MP4 (1800f @ 60fps (30.00s DVR + AAC audio -> live (0.0s))) · pkg ./cmd/game'));
  assert.ok(mp4Msg.includes('Workspace: /tmp/mygame'));
  assert.ok(mp4Msg.includes('Context:\n[00:01.000] [LOG] Level 1 started'));
  assert.doesNotMatch(mp4Msg, /^###|\*\*|```|`/m, 'Plain-text capture message must not contain raw Markdown syntax');

  const frameMsg = formatCaptureMessage(
    {
      captureId: 'abcdef0123456789abcdef0123456789',
      filename: 'playtest-bug-456.png',
      mimeType: 'image/png',
      resourceUri: 'playtest://captures/abcdef0123456789abcdef0123456789/playtest-bug-456.png',
      filePath: '/tmp/playtest-bug-456.png',
      bytesWritten: 512,
    },
    {
      workspace: '/tmp/mygame',
      pkg: '.',
      resolution: '640x360',
      frameOffset: '-2.40s',
    }
  );
  assert.ok(frameMsg.startsWith('[Game Studio · Playtest Frame]\n\nFile: /tmp/playtest-bug-456.png'));
  assert.ok(frameMsg.includes('Target: 640x360 PNG (-2.40s) · pkg .'));
  assert.doesNotMatch(frameMsg, /^###|\*\*|```|`/m);

  const buildMsg = formatBuildErrorMessage({
    workspace: '/tmp/mygame',
    pkg: './cmd/game',
    note: 'broke after physics refactor',
    buildError: './main.go:12:4: undefined: playerSpeed',
  });
  assert.ok(buildMsg.startsWith('[Game Studio · Build Error]\nbroke after physics refactor\n\n'));
  assert.ok(buildMsg.includes('Target: Go WASM · pkg ./cmd/game'));
  assert.ok(buildMsg.includes('Workspace: /tmp/mygame'));
  assert.ok(buildMsg.includes('Context:\n./main.go:12:4: undefined: playerSpeed'));
  assert.doesNotMatch(buildMsg, /^###|\*\*|```|`/m, 'Plain-text build error must not contain raw Markdown syntax');

  const studioMsg = formatStudioErrorMessage({
    workspace: '/tmp/mygame',
    errorTitle: 'Audio Error',
    errorDetail: 'AudioContext failed to resume',
  });
  assert.ok(studioMsg.startsWith('[Game Studio · Studio Error]\nAudio Error\n\nWorkspace: /tmp/mygame'));
  assert.ok(studioMsg.includes('Context:\nAudioContext failed to resume'));
  assert.doesNotMatch(studioMsg, /^###|\*\*|```|`/m, 'Plain-text studio error must not contain raw Markdown syntax');
});

test('Studio theme preference decoupling maps host vs user theme overrides accurately', async () => {
  const { normalizeThemePreference, resolveEffectiveTheme } = await import('../src/utils/mcpApp.ts');

  assert.equal(normalizeThemePreference('host'), 'host');
  assert.equal(normalizeThemePreference('light'), 'light');
  assert.equal(normalizeThemePreference('dark'), 'dark');
  assert.equal(normalizeThemePreference('unknown'), 'host');

  assert.deepEqual(resolveEffectiveTheme('host', 'light', true), { theme: 'light', source: 'host' });
  assert.deepEqual(resolveEffectiveTheme('host', 'dark', false), { theme: 'dark', source: 'host' });
  assert.deepEqual(resolveEffectiveTheme('host', undefined, false), { theme: 'light', source: 'host' });
  assert.deepEqual(resolveEffectiveTheme('light', 'dark', true), { theme: 'light', source: 'user' });
  assert.deepEqual(resolveEffectiveTheme('dark', 'light', false), { theme: 'dark', source: 'user' });
});

test('UI chrome, modals, and index.html contain zero OS emojis', () => {
  const filesToAudit = [
    path.join(repoRoot, 'index.html'),
    path.join(repoRoot, 'src', 'ui', 'icons.ts'),
    path.join(repoRoot, 'src', 'ui', 'PlaytestStudioUI.ts'),
    path.join(repoRoot, 'src', 'ui', 'StudioModals.ts'),
    path.join(repoRoot, 'src', 'utils', 'api.ts'),
  ];
  // Match pictographic/presentation emojis and symbol variation selectors banned from studio chrome
  const emojiRegex = /[\p{Extended_Pictographic}\uFE0F]/u;
  for (const filePath of filesToAudit) {
    const content = fs.readFileSync(filePath, 'utf-8');
    const match = emojiRegex.exec(content);
    assert.equal(
      match,
      null,
      `Found banned OS emoji ${match ? JSON.stringify(match[0]) : ''} in ${path.relative(repoRoot, filePath)}`
    );
  }
});

test('Settings dialog bundle includes MCP Server configuration panel and reload tool wiring', () => {
  const appHtmlPath = path.join(repoRoot, 'mcp', 'playtest', 'assets', 'app.html');
  const html = fs.readFileSync(appHtmlPath, 'utf-8');
  for (const token of [
    'MCP Server',
    'Google Cloud project',
    'Region',
    'Gemini API key',
    'Reload MCP Server',
    'playtest_reload_mcp',
  ]) {
    assert.ok(html.includes(token), `Expected bundled app.html to include ${JSON.stringify(token)}`);
  }
  assert.ok(!html.includes('btn-open-mcp-tab'), 'General tab must not duplicate an MCP navigation button');
});
