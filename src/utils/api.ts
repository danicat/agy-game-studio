/**
 * Copyright 2026 Google LLC
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import {
  attachPlaytestContext,
  callPlaytestTool,
  clearPlaytestContext,
  downloadPlaytestFile,
  getHostCapabilities,
  sendPlaytestMessage,
  type RequestOptions,
  type StudioThemePreference,
} from './mcpApp.ts';

export type MCPAuthMode = 'auto' | 'vertex' | 'apikey';

export interface MCPConfigView {
  authMode: MCPAuthMode;
  googleCloudProject: string;
  googleCloudLocation: string;
  hasGeminiApiKey: boolean;
}

export interface MCPConfigUpdate {
  authMode?: MCPAuthMode;
  googleCloudProject?: string;
  googleCloudLocation?: string;
  geminiApiKey?: string;
  clearGeminiApiKey?: boolean;
}

export interface EnvStatus {
  genAiMode: string;
  genAiConfigured: boolean;
  genAiDetail: string;
  goToolchain: string;
  wasmReady: boolean;
}

export interface OpenPlaytestPayload {
  workspace?: string;
  pkg?: string;
  packages?: string[];
  hasGoMod?: boolean;
  autoBuild?: boolean;
  muted?: boolean;
  dvrDurationSec?: number;
  theme?: StudioThemePreference;
  runnerOrigin?: string;
}

export interface PlaytestStatePayload extends OpenPlaytestPayload {
  captureUploadUrl?: string;
  uploadToken?: string;
  envStatus?: EnvStatus;
  mcpConfig?: MCPConfigView;
  reloadedAt?: string;
}

export interface FsInfoResponse {
  defaultDir: string;
  downloadsDir: string;
  desktopDir: string;
  homeDir: string;
  workspaceDir: string;
}

export interface FsListDirectoryEntry {
  name: string;
  path: string;
  type: 'directory';
  hasGoMod: boolean;
}

export interface FsListResponse {
  dir: string;
  parentDir: string | null;
  directories: FsListDirectoryEntry[];
  hasGoMod: boolean;
  packages: string[];
  defaultPkg: string;
}

export interface BuildWasmSuccess {
  ok: true;
  status: 200;
  buildId: string;
  workspace: string;
  pkg: string;
  wasmBytes: number;
  durationMs: number;
  runnerUrl: string;
  wasmUrl: string;
}

export interface BuildWasmFailure {
  ok: false;
  status: 422;
  error: string;
  compilerOutput: string;
  workspace: string;
  pkg: string;
  exitCode: number;
}

export type BuildWasmResult = BuildWasmSuccess | BuildWasmFailure;

export interface SaveCaptureResult {
  captureId: string;
  filename: string;
  mimeType: string;
  resourceUri: string;
  filePath: string;
  bytesWritten: number;
}

export interface SendBugToChatParams {
  filename?: string;
  imageDataUrl?: string;
  captureBytes?: Uint8Array;
  mimeType?: string;
  note?: string;
  consoleLogs?: string[];
  workspace?: string;
  pkg?: string;
  frameOffset?: string;
  resolution?: string;
  width?: number;
  height?: number;
}

export interface SendBuildErrorToChatParams {
  buildError: string;
  note?: string;
  workspace?: string;
  pkg?: string;
}

export interface SendStudioErrorToChatParams {
  errorTitle: string;
  errorDetail?: string;
  workspace?: string;
}

export interface SendToChatResponse {
  success: boolean;
  mode: 'screenshot' | 'build-error' | 'studio-error';
  filePath?: string;
  filename?: string;
  resourceUri?: string;
}

let activeWorkspacePath = '';
const workspaceChangeListeners: Array<(workspace: string) => void> = [];

export function getWorkspacePath(): string {
  return activeWorkspacePath;
}

export function setWorkspacePath(workspacePath: string): void {
  const trimmed = workspacePath.trim();
  activeWorkspacePath = trimmed;
  for (const cb of workspaceChangeListeners) {
    cb(trimmed);
  }
}

export function onWorkspaceChange(cb: (workspace: string) => void): void {
  workspaceChangeListeners.push(cb);
}

export async function savePreferences(prefs: {
  workspace?: string;
  pkg?: string;
  muted?: boolean;
  dvrDurationSec?: number;
  theme?: StudioThemePreference;
  authMode?: MCPAuthMode;
  googleCloudProject?: string;
  googleCloudLocation?: string;
  geminiApiKey?: string;
  clearGeminiApiKey?: boolean;
}): Promise<void> {
  if (!getHostCapabilities().connected) return;
  await callPlaytestTool('playtest_set_preferences', prefs);
}

export async function reloadMcpServer(
  update?: MCPConfigUpdate
): Promise<PlaytestStatePayload> {
  const args: Record<string, unknown> = {};
  if (update) {
    if (update.authMode !== undefined) args.authMode = update.authMode;
    if (update.googleCloudProject !== undefined) args.googleCloudProject = update.googleCloudProject;
    if (update.googleCloudLocation !== undefined) args.googleCloudLocation = update.googleCloudLocation;
    if (update.geminiApiKey !== undefined && update.geminiApiKey.trim() !== '') {
      args.geminiApiKey = update.geminiApiKey.trim();
    }
    if (update.clearGeminiApiKey) args.clearGeminiApiKey = true;
  }
  const state = await callPlaytestTool<PlaytestStatePayload>('playtest_reload_mcp', args);
  if (typeof state.captureUploadUrl === 'string' && typeof state.uploadToken === 'string') {
    setCaptureUploadConfig(state.captureUploadUrl, state.uploadToken);
  }
  return state;
}

export async function clearAttachedChatContext(): Promise<void> {
  await clearPlaytestContext();
}

export interface BuildWasmProgress {
  progress: number;
  total?: number;
  message?: string;
}

export async function buildWasm(params: {
  workspace: string;
  pkg?: string;
  signal?: AbortSignal;
  onProgress?: (progress: BuildWasmProgress) => void;
}): Promise<BuildWasmResult> {
  const workspace = params.workspace.trim();
  if (!workspace) {
    throw new Error('Workspace path is required to compile Go WASM.');
  }
  const pkg = params.pkg?.trim() || undefined;
  const callOptions: RequestOptions = {
    signal: params.signal,
    timeout: 120_000,
    resetTimeoutOnProgress: true,
    onprogress: params.onProgress
      ? (p) => {
          params.onProgress?.({
            progress: p.progress,
            total: p.total,
            message: p.message,
          });
        }
      : undefined,
  };
  const raw = await callPlaytestTool<Record<string, any>>(
    'playtest_build',
    {
      workspace,
      pkg,
    },
    callOptions
  );

  if (raw.ok === false || raw.status === 422) {
    return {
      ok: false,
      status: 422,
      error: raw.error || 'Go WASM compilation failed',
      compilerOutput: raw.compilerOutput || raw.error || 'Unknown compilation error',
      workspace: raw.workspace || workspace,
      pkg: raw.pkg || pkg || '.',
      exitCode: typeof raw.exitCode === 'number' ? raw.exitCode : 1,
    };
  }

  return {
    ok: true,
    status: 200,
    buildId: String(raw.buildId || ''),
    workspace: String(raw.workspace || workspace),
    pkg: String(raw.pkg || pkg || '.'),
    wasmBytes: Number(raw.wasmBytes ?? 0),
    durationMs: Number(raw.durationMs ?? 0),
    runnerUrl: String(raw.runnerUrl || ''),
    wasmUrl: String(raw.wasmUrl || ''),
  };
}

/**
 * Canonical plain-text wire envelope for Playtest Frame (.png) and DVR MP4 captures.
 * Strictly plain text with zero Markdown syntax (`###`, `**`, backticks, or code fences).
 */
export function formatCaptureMessage(
  saved: SaveCaptureResult,
  params: SendBugToChatParams
): string {
  const isMp4 =
    saved.filename.toLowerCase().endsWith('.mp4') ||
    saved.mimeType.toLowerCase() === 'video/mp4';
  const kind = isMp4 ? 'DVR MP4' : 'Playtest Frame';
  const fmt = isMp4 ? 'MP4' : 'PNG';
  const resolution = params.resolution || 'canvas';
  const frameOffset = params.frameOffset || 'live';
  const workspace = params.workspace || getWorkspacePath() || '.';
  const pkg = params.pkg || '.';

  const lines: string[] = [`[Game Studio · ${kind}]`];
  if (params.note && params.note.trim()) {
    lines.push(params.note.trim());
  }
  lines.push(
    '',
    `File: ${saved.filePath}`,
    `Resource: ${saved.resourceUri}`,
    `Target: ${resolution} ${fmt} (${frameOffset}) · pkg ${pkg}`,
    `Workspace: ${workspace}`
  );

  const logs = Array.isArray(params.consoleLogs) ? params.consoleLogs.slice(-50) : [];
  if (logs.length > 0) {
    lines.push('', 'Context:', ...logs);
  }

  return lines.join('\n');
}

let cachedCaptureUploadUrl = '';
let cachedCaptureUploadToken = '';

export function setCaptureUploadConfig(url: string, token: string): void {
  cachedCaptureUploadUrl = url.trim();
  cachedCaptureUploadToken = token.trim();
}

export function clearCaptureUploadConfig(): void {
  cachedCaptureUploadUrl = '';
  cachedCaptureUploadToken = '';
}

export async function fetchPlaytestSessionState(): Promise<PlaytestStatePayload> {
  const state = await callPlaytestTool<PlaytestStatePayload>('playtest_get_state', {});
  if (typeof state.captureUploadUrl === 'string' && typeof state.uploadToken === 'string') {
    setCaptureUploadConfig(state.captureUploadUrl, state.uploadToken);
  }
  return state;
}

async function resolveCaptureUploadConfig(): Promise<{ url: string; token: string }> {
  if ((!cachedCaptureUploadUrl || !cachedCaptureUploadToken) && getHostCapabilities().canCallServerTools) {
    await fetchPlaytestSessionState();
  }
  if (!cachedCaptureUploadUrl || !cachedCaptureUploadToken) {
    throw new Error(
      'Capture HTTP upload endpoint and token were not provided by playtest_get_state.'
    );
  }
  return { url: cachedCaptureUploadUrl, token: cachedCaptureUploadToken };
}

function decodeBase64DataUrl(dataUrl: string): { mimeType: string; bytes: Uint8Array } {
  const trimmed = dataUrl.trim();
  const match = /^data:(image\/(?:png|gif|jpeg|webp)|video\/mp4);base64,([A-Za-z0-9+/=\s]+)$/i.exec(
    trimmed
  );
  if (!match) {
    throw new Error(
      'Invalid capture payload: expected base64 data:image/(png|gif|jpeg|webp);base64,... or data:video/mp4;base64,...'
    );
  }
  const mimeType = match[1].toLowerCase();
  const cleanB64 = match[2].replace(/\s+/g, '');
  const binStr = atob(cleanB64);
  const bytes = new Uint8Array(binStr.length);
  for (let i = 0; i < binStr.length; i++) {
    bytes[i] = binStr.charCodeAt(i);
  }
  if (bytes.byteLength === 0) {
    throw new Error('Capture payload is empty.');
  }
  return { mimeType, bytes };
}

export async function uploadCaptureToUrl(
  baseUrl: string,
  params: SendBugToChatParams,
  uploadToken: string
): Promise<SaveCaptureResult> {
  const token = (uploadToken || '').trim();
  if (!token) {
    throw new Error('Capture upload token is required for X-Playtest-Token authentication.');
  }

  let mimeType = (params.mimeType || '').trim();
  let bytes: Uint8Array;

  if (params.captureBytes && params.captureBytes.byteLength > 0) {
    bytes = params.captureBytes;
    if (!mimeType) {
      mimeType = params.filename?.toLowerCase().endsWith('.mp4') ? 'video/mp4' : 'image/png';
    }
  } else if (params.imageDataUrl) {
    const decoded = decodeBase64DataUrl(params.imageDataUrl);
    bytes = decoded.bytes;
    if (!mimeType) {
      mimeType = decoded.mimeType;
    }
  } else {
    throw new Error('Capture bytes or data URL is required to save a Playtest capture.');
  }

  const filename =
    params.filename ||
    (mimeType === 'video/mp4'
      ? `playtest-clip-${Date.now()}.mp4`
      : `playtest-bug-${Date.now()}.png`);

  const targetUrl = new URL(baseUrl);
  targetUrl.searchParams.set('filename', filename);

  const response = await fetch(targetUrl.toString(), {
    method: 'POST',
    headers: {
      'Content-Type': mimeType,
      'X-Playtest-Token': token,
    },
    body: bytes as BufferSource,
  });

  const text = await response.text();
  let jsonBody: Record<string, any> | null = null;
  if (text) {
    try {
      jsonBody = JSON.parse(text) as Record<string, any>;
    } catch {
      jsonBody = null;
    }
  }

  if (!response.ok) {
    const detail = jsonBody?.error || text || `HTTP ${response.status}`;
    throw new Error(`Failed to upload capture (${response.status}): ${detail}`);
  }
  if (!jsonBody) {
    throw new Error('Capture HTTP upload returned invalid JSON.');
  }
  return jsonBody as SaveCaptureResult;
}

export async function saveCapture(params: SendBugToChatParams): Promise<SaveCaptureResult> {
  const { url, token } = await resolveCaptureUploadConfig();
  return uploadCaptureToUrl(url, params, token);
}

const MAX_INLINE_MESSAGE_IMAGE_BYTES = 512 * 1024;

function extractInlineImageForMessage(
  params: SendBugToChatParams
): { data: string; mimeType: string } | undefined {
  if (!getHostCapabilities().canMessageImage || !params.imageDataUrl) {
    return undefined;
  }
  const trimmed = params.imageDataUrl.trim();
  const match = /^data:(image\/(?:png|jpeg|webp));base64,([A-Za-z0-9+/=\s]+)$/i.exec(trimmed);
  if (!match) {
    return undefined;
  }
  const cleanB64 = match[2].replace(/\s+/g, '');
  const estimatedBytes = Math.floor((cleanB64.length * 3) / 4);
  if (estimatedBytes <= 0 || estimatedBytes > MAX_INLINE_MESSAGE_IMAGE_BYTES) {
    return undefined;
  }
  return {
    mimeType: match[1].toLowerCase(),
    data: cleanB64,
  };
}

export async function sendBugToChat(params: SendBugToChatParams): Promise<SendToChatResponse> {
  const saved = await saveCapture(params);
  const messageText = formatCaptureMessage(saved, params);
  const inlineImage = extractInlineImageForMessage(params);
  await sendPlaytestMessage(messageText, inlineImage);
  return {
    success: true,
    mode: 'screenshot',
    filePath: saved.filePath,
    filename: saved.filename,
    resourceUri: saved.resourceUri,
  };
}

export interface DownloadCaptureResponse {
  downloaded: boolean;
  cancelled: boolean;
  filename: string;
  resourceUri: string;
  filePath: string;
}

export async function downloadCaptureFile(
  params: SendBugToChatParams
): Promise<DownloadCaptureResponse> {
  const saved = await saveCapture(params);
  const defaultDesc =
    saved.mimeType === 'video/mp4'
      ? 'Playtest DVR MP4 capture from Game Studio'
      : 'Playtest screenshot capture from Game Studio';
  const result = await downloadPlaytestFile([
    {
      type: 'resource_link',
      uri: saved.resourceUri,
      name: saved.filename,
      mimeType: saved.mimeType,
      description: params.note?.trim() || defaultDesc,
    },
  ]);
  return {
    downloaded: result.downloaded,
    cancelled: result.cancelled,
    filename: saved.filename,
    resourceUri: saved.resourceUri,
    filePath: saved.filePath,
  };
}

export async function attachBugToChat(params: SendBugToChatParams): Promise<SendToChatResponse> {
  const saved = await saveCapture(params);
  const summary = formatCaptureMessage(saved, params);
  const defaultDesc =
    saved.mimeType === 'video/mp4'
      ? 'Playtest DVR MP4 attached from Game Studio'
      : 'Playtest screenshot attached from Game Studio';
  await attachPlaytestContext(summary, {
    type: 'resource_link',
    uri: saved.resourceUri,
    name: saved.filename,
    mimeType: saved.mimeType,
    description: params.note?.trim() || defaultDesc,
  });
  return {
    success: true,
    mode: 'screenshot',
    filePath: saved.filePath,
    filename: saved.filename,
    resourceUri: saved.resourceUri,
  };
}

export function formatBuildErrorMessage(params: SendBuildErrorToChatParams): string {
  const workspace = params.workspace || getWorkspacePath() || '.';
  const pkg = params.pkg || '.';
  const lines: string[] = ['[Game Studio · Build Error]'];
  if (params.note && params.note.trim()) {
    lines.push(params.note.trim());
  }
  lines.push(
    '',
    `Target: Go WASM · pkg ${pkg}`,
    `Workspace: ${workspace}`,
    '',
    'Context:',
    params.buildError.trim()
  );
  return lines.join('\n');
}

export async function sendBuildErrorToChat(
  params: SendBuildErrorToChatParams
): Promise<SendToChatResponse> {
  await sendPlaytestMessage(formatBuildErrorMessage(params));
  return {
    success: true,
    mode: 'build-error',
  };
}

export async function attachBuildErrorToChat(
  params: SendBuildErrorToChatParams
): Promise<SendToChatResponse> {
  await attachPlaytestContext(formatBuildErrorMessage(params));
  return {
    success: true,
    mode: 'build-error',
  };
}

export function formatStudioErrorMessage(params: SendStudioErrorToChatParams): string {
  const errorTitle = params.errorTitle.trim() || 'Game Studio Error';
  const detail = (params.errorDetail && params.errorDetail.trim()) || errorTitle;
  const workspace = params.workspace || getWorkspacePath() || '.';
  return [
    '[Game Studio · Studio Error]',
    errorTitle,
    '',
    `Workspace: ${workspace}`,
    '',
    'Context:',
    detail,
  ].join('\n');
}

export async function sendStudioErrorToChat(
  params: SendStudioErrorToChatParams
): Promise<SendToChatResponse> {
  await sendPlaytestMessage(formatStudioErrorMessage(params));
  return {
    success: true,
    mode: 'studio-error',
  };
}

export async function fetchFsInfo(): Promise<FsInfoResponse> {
  return callPlaytestTool<FsInfoResponse>('playtest_fs_info', {
    workspace: getWorkspacePath() || undefined,
  });
}

export async function fetchFsList(dir: string): Promise<FsListResponse> {
  return callPlaytestTool<FsListResponse>('playtest_fs_list', {
    dir: dir.trim() || undefined,
  });
}
