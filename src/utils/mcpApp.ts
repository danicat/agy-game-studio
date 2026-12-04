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
  App,
  applyDocumentTheme,
  applyHostFonts,
  applyHostStyleVariables,
  type McpUiDisplayMode,
  type McpUiDownloadFileRequest,
  type McpUiHostCapabilities,
  type McpUiHostContext,
  type McpUiMessageRequest,
} from '@modelcontextprotocol/ext-apps/app-with-deps';

declare const __APP_VERSION__: string | undefined;

export type RequestOptions = NonNullable<Parameters<App['callServerTool']>[1]>;
export type DownloadableResource = McpUiDownloadFileRequest['params']['contents'][number];
export type ResourceLink = Extract<DownloadableResource, { type: 'resource_link' }>;
export type EmbeddedResource = Extract<DownloadableResource, { type: 'resource' }>;
export type MessageContentBlock = McpUiMessageRequest['params']['content'][number];
export type StudioThemePreference = 'host' | 'light' | 'dark';

export interface PlaytestHostCapabilities {
  connected: boolean;
  raw?: McpUiHostCapabilities;
  canMessage: boolean;
  canMessageImage: boolean;
  canUpdateModelContext: boolean;
  canUpdateModelContextResourceLink: boolean;
  canCallServerTools: boolean;
  canReadServerResources: boolean;
  canOpenLinks: boolean;
  canDownloadFile: boolean;
  canLog: boolean;
  displayMode: McpUiDisplayMode;
  availableDisplayModes: McpUiDisplayMode[];
  canFullscreen: boolean;
}

export interface ConnectMcpAppHandlers {
  onToolInput?: (args: Record<string, unknown>) => void;
  onToolResult?: (structuredContent: Record<string, unknown>, rawResult: unknown) => void;
  onToolCancelled?: (reason?: string) => void;
  onHostCapabilitiesChange?: (caps: PlaytestHostCapabilities) => void;
  onThemeChange?: (theme: 'light' | 'dark') => void;
  onTeardown?: () => void | Promise<void>;
}

/**
 * Abort-safe concurrency queue keeping in-flight `tools/call` requests under the host's
 * 4-in-flight cap. Acquired slots are always held until the underlying promise settles
 * so aborted-while-in-flight calls never leak extra concurrent wire requests.
 */
export class RpcConcurrencyQueue {
  private readonly maxConcurrent: number;
  private inFlight = 0;
  private readonly waiters: Array<() => void> = [];

  constructor(maxConcurrent = 3) {
    if (!Number.isInteger(maxConcurrent) || maxConcurrent < 1) {
      throw new Error(`Invalid maxConcurrent=${maxConcurrent}; must be a positive integer.`);
    }
    this.maxConcurrent = maxConcurrent;
  }

  public get activeCount(): number {
    return this.inFlight;
  }

  public get pendingCount(): number {
    return this.waiters.length;
  }

  public run<T>(fn: () => Promise<T>, signal?: AbortSignal): Promise<T> {
    if (signal?.aborted) {
      return Promise.reject(createAbortError(signal));
    }

    const execute = (): Promise<T> => {
      this.inFlight++;
      let result: Promise<T>;
      try {
        result = Promise.resolve().then(fn);
      } catch (err) {
        result = Promise.reject(err);
      }
      return result.finally(() => {
        this.inFlight = Math.max(0, this.inFlight - 1);
        const next = this.waiters.shift();
        if (next) {
          next();
        }
      });
    };

    if (this.inFlight < this.maxConcurrent) {
      return execute();
    }

    return new Promise<T>((resolve, reject) => {
      let settled = false;

      const onAbort = () => {
        if (settled) return;
        settled = true;
        const idx = this.waiters.indexOf(onReady);
        if (idx >= 0) {
          this.waiters.splice(idx, 1);
        }
        reject(createAbortError(signal));
      };

      const onReady = () => {
        if (settled) {
          const next = this.waiters.shift();
          if (next) next();
          return;
        }
        settled = true;
        signal?.removeEventListener('abort', onAbort);
        if (signal?.aborted) {
          reject(createAbortError(signal));
          const next = this.waiters.shift();
          if (next) next();
          return;
        }
        execute().then(resolve, reject);
      };

      signal?.addEventListener('abort', onAbort, { once: true });
      this.waiters.push(onReady);
    });
  }
}

function createAbortError(signal?: AbortSignal): Error {
  if (signal?.reason instanceof Error) {
    return signal.reason;
  }
  const err = new Error(
    typeof signal?.reason === 'string' && signal.reason.trim()
      ? signal.reason
      : 'MCP RPC request aborted.'
  );
  err.name = 'AbortError';
  return err;
}

export function normalizeThemePreference(value: unknown): StudioThemePreference {
  if (value === 'light' || value === 'dark' || value === 'host') {
    return value;
  }
  return 'host';
}

export function resolveEffectiveTheme(
  pref: StudioThemePreference,
  hostTheme?: 'light' | 'dark',
  systemPrefersDark = true
): { theme: 'light' | 'dark'; source: 'host' | 'user' } {
  if (pref === 'light' || pref === 'dark') {
    return { theme: pref, source: 'user' };
  }
  const resolvedHost =
    hostTheme === 'light' || hostTheme === 'dark'
      ? hostTheme
      : systemPrefersDark
        ? 'dark'
        : 'light';
  return { theme: resolvedHost, source: 'host' };
}

export function deriveHostCapabilities(
  connected: boolean,
  hostCaps?: McpUiHostCapabilities | null,
  hostContext?: Partial<McpUiHostContext> | null
): PlaytestHostCapabilities {
  if (!connected) {
    return {
      connected: false,
      raw: undefined,
      canMessage: false,
      canMessageImage: false,
      canUpdateModelContext: false,
      canUpdateModelContextResourceLink: false,
      canCallServerTools: false,
      canReadServerResources: false,
      canOpenLinks: false,
      canDownloadFile: false,
      canLog: false,
      displayMode: 'inline',
      availableDisplayModes: ['inline'],
      canFullscreen: false,
    };
  }

  const displayMode: McpUiDisplayMode =
    hostContext?.displayMode === 'fullscreen' || hostContext?.displayMode === 'pip'
      ? hostContext.displayMode
      : 'inline';
  const availableDisplayModes: McpUiDisplayMode[] =
    Array.isArray(hostContext?.availableDisplayModes) && hostContext.availableDisplayModes.length > 0
      ? [...hostContext.availableDisplayModes]
      : ['inline'];

  return {
    connected: true,
    raw: hostCaps ?? undefined,
    canMessage: Boolean(hostCaps?.message),
    canMessageImage: Boolean(hostCaps?.message?.image),
    canUpdateModelContext: Boolean(hostCaps?.updateModelContext),
    canUpdateModelContextResourceLink: Boolean(hostCaps?.updateModelContext?.resourceLink),
    canCallServerTools: Boolean(hostCaps?.serverTools),
    canReadServerResources: Boolean(hostCaps?.serverResources),
    canOpenLinks: Boolean(hostCaps?.openLinks),
    canDownloadFile: Boolean(hostCaps?.downloadFile),
    canLog: Boolean(hostCaps?.logging),
    displayMode,
    availableDisplayModes,
    canFullscreen: availableDisplayModes.includes('fullscreen'),
  };
}

let activeApp: App | null = null;
let currentCapabilities: PlaytestHostCapabilities = deriveHostCapabilities(false);
let themePreference: StudioThemePreference = 'host';
let lastHostTheme: 'light' | 'dark' | undefined;
let lastHostVariables: NonNullable<NonNullable<McpUiHostContext['styles']>['variables']> | undefined;
const rpcQueue = new RpcConcurrencyQueue(3);

function applyThemeToDocument(theme: 'light' | 'dark', source: 'host' | 'user'): void {
  if (typeof document === 'undefined') return;
  document.documentElement.dataset.themeSource = source;
  applyDocumentTheme(theme);
  const isLight = theme === 'light';
  document.documentElement.classList.toggle('light', isLight);
  document.documentElement.classList.toggle('dark', !isLight);
  document.body?.classList.toggle('light', isLight);
  document.body?.classList.toggle('dark', !isLight);
}

function getSystemPrefersDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true;
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

export function getThemePreference(): StudioThemePreference {
  return themePreference;
}

export function setThemePreference(
  pref: StudioThemePreference,
  onThemeChange?: (theme: 'light' | 'dark') => void
): void {
  themePreference = normalizeThemePreference(pref);
  const resolved = resolveEffectiveTheme(themePreference, lastHostTheme, getSystemPrefersDark());
  applyThemeToDocument(resolved.theme, resolved.source);
  if (resolved.source === 'host' && lastHostVariables) {
    applyHostStyleVariables(lastHostVariables);
  }
  onThemeChange?.(resolved.theme);
  if (typeof window !== 'undefined') {
    window.dispatchEvent(
      new CustomEvent('studio-theme-change', {
        detail: { theme: resolved.theme, source: resolved.source, preference: themePreference },
      })
    );
  }
}

function applyContextStyles(
  ctx: Partial<McpUiHostContext> | undefined,
  onThemeChange?: (theme: 'light' | 'dark') => void
): void {
  if (!ctx) return;
  if (ctx.theme === 'light' || ctx.theme === 'dark') {
    lastHostTheme = ctx.theme;
  }
  if (ctx.styles?.variables) {
    lastHostVariables = { ...(lastHostVariables ?? {}), ...ctx.styles.variables };
  }
  if (ctx.styles?.css?.fonts) {
    applyHostFonts(ctx.styles.css.fonts);
  }

  if (themePreference === 'host') {
    const resolved = resolveEffectiveTheme('host', lastHostTheme, getSystemPrefersDark());
    applyThemeToDocument(resolved.theme, 'host');
    if (ctx.styles?.variables) {
      applyHostStyleVariables(ctx.styles.variables);
    }
    onThemeChange?.(resolved.theme);
    if (typeof window !== 'undefined') {
      window.dispatchEvent(
        new CustomEvent('studio-theme-change', {
          detail: { theme: resolved.theme, source: 'host', preference: 'host' },
        })
      );
    }
  }
}

function extractToolResultText(content: unknown): string {
  if (!Array.isArray(content)) return '';
  return content
    .map((item) => {
      if (
        item &&
        typeof item === 'object' &&
        (item as { type?: unknown }).type === 'text' &&
        typeof (item as { text?: unknown }).text === 'string'
      ) {
        return (item as { text: string }).text;
      }
      return '';
    })
    .filter(Boolean)
    .join('\n')
    .trim();
}

export async function connectMcpApp(
  handlers: ConnectMcpAppHandlers = {}
): Promise<PlaytestHostCapabilities> {
  if (activeApp) {
    currentCapabilities = deriveHostCapabilities(
      true,
      activeApp.getHostCapabilities(),
      activeApp.getHostContext()
    );
    handlers.onHostCapabilitiesChange?.(currentCapabilities);
    return currentCapabilities;
  }

  const appVersion =
    typeof __APP_VERSION__ !== 'undefined' ? __APP_VERSION__ : '0.0.0-dev';
  const app = new App(
    { name: 'Game Studio', version: appVersion },
    { availableDisplayModes: ['inline', 'fullscreen'] },
    { autoResize: true, strict: true }
  );

  // Register v2 event listeners and teardown handler BEFORE connect() so no initial notifications are missed.
  app.addEventListener('toolinput', (params) => {
    const args = params?.arguments && typeof params.arguments === 'object' ? params.arguments : {};
    handlers.onToolInput?.(args);
  });

  app.addEventListener('toolresult', (result) => {
    if (!result) return;
    if (result.isError) {
      const errText = extractToolResultText(result.content);
      console.error('[MCP App] Tool result returned error:', errText);
      return;
    }
    const structured =
      result.structuredContent && typeof result.structuredContent === 'object'
        ? (result.structuredContent as Record<string, unknown>)
        : {};
    handlers.onToolResult?.(structured, result);
  });

  app.addEventListener('toolcancelled', (params) => {
    handlers.onToolCancelled?.(params?.reason);
  });

  app.addEventListener('hostcontextchanged', (ctx) => {
    applyContextStyles(ctx, handlers.onThemeChange);
    if (activeApp) {
      currentCapabilities = deriveHostCapabilities(
        true,
        activeApp.getHostCapabilities(),
        activeApp.getHostContext()
      );
      handlers.onHostCapabilitiesChange?.(currentCapabilities);
    }
  });

  app.onteardown = async () => {
    try {
      await handlers.onTeardown?.();
    } catch (err) {
      console.error('[MCP App] Teardown handler failed:', err);
    }
    return {};
  };

  try {
    await app.connect();
    activeApp = app;

    const hostCtx = app.getHostContext();
    applyContextStyles(hostCtx, handlers.onThemeChange);

    currentCapabilities = deriveHostCapabilities(true, app.getHostCapabilities(), hostCtx);
    handlers.onHostCapabilitiesChange?.(currentCapabilities);
    return currentCapabilities;
  } catch (err) {
    activeApp = null;
    currentCapabilities = deriveHostCapabilities(false);
    throw err;
  }
}

/**
 * Safely recovers the MCP App session without closing an already live connection or sending a
 * duplicate `ui/initialize` handshake over `window.parent`. If connected, re-applies host styles
 * and returns live capabilities so the caller can reset UI state and re-fetch `playtest_get_state`.
 * Only initiates a fresh `connectMcpApp()` handshake when no connection was established yet.
 */
export async function reconnectMcpApp(
  handlers: ConnectMcpAppHandlers = {}
): Promise<PlaytestHostCapabilities> {
  if (activeApp) {
    const hostCtx = activeApp.getHostContext();
    applyContextStyles(hostCtx, handlers.onThemeChange);
    currentCapabilities = deriveHostCapabilities(true, activeApp.getHostCapabilities(), hostCtx);
    handlers.onHostCapabilitiesChange?.(currentCapabilities);
    return currentCapabilities;
  }
  return connectMcpApp(handlers);
}

export function getHostCapabilities(): PlaytestHostCapabilities {
  return currentCapabilities;
}

export async function callPlaytestTool<T = Record<string, unknown>>(
  name: string,
  args: Record<string, unknown> = {},
  options?: RequestOptions
): Promise<T> {
  if (!activeApp) {
    throw new Error(
      `Cannot call MCP tool "${name}": Playtest MCP App is not connected to an Antigravity host.`
    );
  }
  const app = activeApp;
  const result = await rpcQueue.run(
    () =>
      app.callServerTool(
        {
          name,
          arguments: args,
        },
        options
      ),
    options?.signal
  );
  if (result.isError) {
    const msg = extractToolResultText(result.content) || `MCP tool "${name}" failed.`;
    throw new Error(msg);
  }
  if (result.structuredContent && typeof result.structuredContent === 'object') {
    return result.structuredContent as T;
  }
  const text = extractToolResultText(result.content);
  if (text) {
    try {
      return JSON.parse(text) as T;
    } catch {
      return { text } as unknown as T;
    }
  }
  return {} as T;
}

export async function sendPlaytestMessage(
  text: string,
  inlineImage?: { data: string; mimeType: string }
): Promise<void> {
  if (!activeApp) {
    throw new Error('Cannot send message: Playtest MCP App is not connected.');
  }
  if (!currentCapabilities.canMessage) {
    throw new Error('The host does not support sending chat messages from this pane.');
  }
  const content: MessageContentBlock[] = [{ type: 'text', text }];
  if (inlineImage && currentCapabilities.canMessageImage) {
    content.push({
      type: 'image',
      data: inlineImage.data,
      mimeType: inlineImage.mimeType,
    });
  }
  const res = await activeApp.sendMessage({
    role: 'user',
    content,
  });
  if (res?.isError) {
    throw new Error('Host rejected ui/message request.');
  }
}

export async function attachPlaytestContext(
  text: string,
  resourceLink?: ResourceLink
): Promise<void> {
  if (!activeApp) {
    throw new Error('Cannot attach context: Playtest MCP App is not connected.');
  }
  if (!currentCapabilities.canUpdateModelContext) {
    throw new Error('The host does not support attaching context to the next message.');
  }
  const content: Array<{ type: 'text'; text: string } | ResourceLink> = [{ type: 'text', text }];
  if (resourceLink && currentCapabilities.canUpdateModelContextResourceLink) {
    content.push(resourceLink);
  }
  await activeApp.updateModelContext({ content });
}

export async function clearPlaytestContext(): Promise<void> {
  if (!activeApp) {
    throw new Error('Cannot clear context: Playtest MCP App is not connected.');
  }
  if (!currentCapabilities.canUpdateModelContext) {
    return;
  }
  await activeApp.updateModelContext({ content: [] });
}

export async function downloadPlaytestFile(
  contents: DownloadableResource[]
): Promise<{ downloaded: boolean; cancelled: boolean }> {
  if (!activeApp) {
    throw new Error('Cannot download file: Playtest MCP App is not connected.');
  }
  if (!currentCapabilities.canDownloadFile) {
    throw new Error('The host does not support ui/download-file from this pane.');
  }
  const res = await activeApp.downloadFile({ contents });
  if (res?.isError) {
    return { downloaded: false, cancelled: true };
  }
  return { downloaded: true, cancelled: false };
}

export async function requestPlaytestDisplayMode(
  mode: McpUiDisplayMode
): Promise<McpUiDisplayMode> {
  if (!activeApp) {
    throw new Error('Cannot switch display mode: Playtest MCP App is not connected.');
  }
  if (!currentCapabilities.availableDisplayModes.includes(mode)) {
    throw new Error(`Host does not support display mode "${mode}".`);
  }
  const res = await activeApp.requestDisplayMode({ mode });
  const actualMode = res?.mode || mode;
  currentCapabilities = deriveHostCapabilities(
    true,
    activeApp.getHostCapabilities(),
    { ...activeApp.getHostContext(), displayMode: actualMode }
  );
  return actualMode;
}
