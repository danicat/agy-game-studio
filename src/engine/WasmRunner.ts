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

import type { CapturedAudioTrack, DvrVideoTrack, RawMuxVideoChunk } from './Mp4Encoder.ts';
import type { RunnerChildMessage, RunnerParentMessage } from '../runner/types.ts';

export interface WasmRunnerCallbacks {
  onFrameRecorded?: () => void;
  onPauseChange?: (paused: boolean) => void;
  onFocusChange?: (focused: boolean) => void;
  onLog?: (level: 'log' | 'warn' | 'error', line: string, allLogs: string[]) => void;
  onPanic?: (message: string, allLogs: string[]) => void;
  onStateChange?: (state: 'idle' | 'loading' | 'running' | 'paused' | 'error') => void;
}

type ChildMessage = RunnerChildMessage;

const MAX_LOG_LINES = 200;
const BOOT_TIMEOUT_MS = 15_000;
const DVR_SYNC_TIMEOUT_MS = 5_000;

export function normalizeRunnerOrigin(rawOriginOrUrl: string): string {
  const trimmed = rawOriginOrUrl.trim();
  if (!trimmed) {
    return '';
  }
  const parsed = new URL(trimmed);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error(`[WasmRunner] Unsupported runner origin protocol: ${parsed.protocol}`);
  }
  return parsed.origin;
}

export function isTrustedRunnerMessageEvent(
  event: Pick<MessageEvent, 'origin' | 'source'>,
  expectedOrigin: string,
  expectedWindow: MessageEventSource | null
): boolean {
  if (!expectedOrigin || event.origin !== expectedOrigin) {
    return false;
  }
  if (expectedWindow && event.source !== expectedWindow) {
    return false;
  }
  return true;
}

export class WasmRunner {
  private container: HTMLElement;
  private callbacks: WasmRunnerCallbacks;

  private iframe: HTMLIFrameElement | null = null;
  private currentRunnerId = 0;
  private activeMessageHandler: ((e: MessageEvent) => void) | null = null;
  private trustedRunnerOrigin = '';
  private activeRunnerOrigin = '';

  private lastFrozenCanvas: HTMLCanvasElement | null = null;
  private dvrVideoTrack: DvrVideoTrack | null = null;
  private dvrEncoderError = '';
  private dvrAudio: CapturedAudioTrack | null = null;
  private dvrSyncSeq = 0;
  private pendingSyncResolvers = new Map<number, () => void>();
  private firstSyncResolver: (() => void) | null = null;

  private paused = false;
  private muted = false;
  private focused = false;
  private running = false;
  private consoleLogs: string[] = [];

  constructor(container: HTMLElement, callbacks: WasmRunnerCallbacks = {}) {
    this.container = container;
    this.callbacks = callbacks;
  }

  public setTrustedRunnerOrigin(origin: string): void {
    this.trustedRunnerOrigin = origin.trim() ? normalizeRunnerOrigin(origin) : '';
  }

  public getTrustedRunnerOrigin(): string {
    return this.trustedRunnerOrigin;
  }

  public isRunning(): boolean {
    return this.running;
  }

  public isPaused(): boolean {
    return this.paused;
  }

  public isMuted(): boolean {
    return this.muted;
  }

  public isFocused(): boolean {
    return this.focused;
  }

  public getConsoleLogs(): string[] {
    return [...this.consoleLogs];
  }

  public clearConsoleLogs(): void {
    this.consoleLogs = [];
  }

  public getFrozenCanvas(): HTMLCanvasElement | null {
    return this.lastFrozenCanvas;
  }

  public getDvrVideoTrack(): DvrVideoTrack | null {
    return this.dvrVideoTrack;
  }

  public getDvrEncoderError(): string {
    return this.dvrEncoderError;
  }

  public getDvrAudio(): CapturedAudioTrack | null {
    return this.dvrAudio;
  }

  /**
   * Mounts the loopback-hosted `/playtest/runner?...` endpoint inside a child `<iframe>`.
   * Frames and 60 FPS H.264 DVR slabs cross origin boundaries via zero-copy `postMessage` Transferables,
   * strictly validated against `runnerOrigin`.
   */
  public async launchBuild(buildId: string, runnerUrl: string): Promise<void> {
    if (!buildId || typeof buildId !== 'string') {
      throw new Error('[WasmRunner] launchBuild requires a non-empty buildId.');
    }
    if (!runnerUrl || typeof runnerUrl !== 'string') {
      throw new Error('[WasmRunner] launchBuild requires a non-empty runnerUrl.');
    }

    this.destroy();
    this.dvrVideoTrack = null;
    this.dvrEncoderError = '';
    this.dvrAudio = null;
    this.clearConsoleLogs();
    this.paused = false;
    this.callbacks.onStateChange?.('loading');

    await this.mountRunnerIframe({ buildId, runnerUrl });
  }

  private postToChild(payload: Omit<RunnerParentMessage, 'source' | 'runnerId'>): void {
    if (!this.iframe?.contentWindow || !this.activeRunnerOrigin) {
      return;
    }
    const msg: RunnerParentMessage = {
      source: 'playtest-runner-parent',
      runnerId: this.currentRunnerId,
      ...payload,
    };
    this.iframe.contentWindow.postMessage(msg, this.activeRunnerOrigin);
  }

  private drawBitmapToCanvas(
    bitmap: ImageBitmap,
    width: number,
    height: number,
    target?: HTMLCanvasElement
  ): HTMLCanvasElement | null {
    const canvas = target || document.createElement('canvas');
    const w = Math.max(1, Math.round(width || bitmap.width));
    const h = Math.max(1, Math.round(height || bitmap.height));
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    const ctx = canvas.getContext('2d');
    if (!ctx) {
      return null;
    }
    ctx.imageSmoothingEnabled = false;
    ctx.clearRect(0, 0, w, h);
    ctx.drawImage(bitmap, 0, 0, w, h);
    return canvas;
  }

  private handleDvrSyncMessage(data: ChildMessage): void {
    if (data.liveFrame?.bitmap) {
      try {
        const w = data.liveFrame.width || data.liveFrame.bitmap.width;
        const h = data.liveFrame.height || data.liveFrame.bitmap.height;
        const nextFrozen = this.drawBitmapToCanvas(
          data.liveFrame.bitmap,
          w,
          h,
          this.lastFrozenCanvas || undefined
        );
        if (nextFrozen) {
          this.lastFrozenCanvas = nextFrozen;
        }
      } finally {
        data.liveFrame.bitmap.close();
      }
    }

    if (data.encoderError) {
      this.dvrEncoderError = data.encoderError;
      this.appendLog('error', `[DVR] ${data.encoderError}`);
    } else if (data.videoTrack) {
      this.dvrEncoderError = '';
    }

    if (
      data.videoTrack &&
      data.videoTrack.slab instanceof Uint8Array &&
      Array.isArray(data.videoTrack.chunks) &&
      data.videoTrack.chunks.length > 0 &&
      data.videoTrack.width > 0 &&
      data.videoTrack.height > 0
    ) {
      const vt = data.videoTrack;
      const configs = Array.isArray(vt.decoderConfigs) ? vt.decoderConfigs : [];
      const unpacked: RawMuxVideoChunk[] = new Array(vt.chunks.length);
      for (let i = 0; i < vt.chunks.length; i++) {
        const m = vt.chunks[i];
        const cfg = m.configIdx >= 0 && m.configIdx < configs.length ? configs[m.configIdx] : undefined;
        unpacked[i] = {
          data: vt.slab.subarray(m.offset, m.offset + m.byteLength),
          type: m.type === 'key' ? 'key' : 'delta',
          timestampUs: m.timestampUs,
          durationUs: m.durationUs,
          decoderConfig: cfg,
        };
      }
      this.dvrVideoTrack = {
        width: vt.width,
        height: vt.height,
        codec: vt.codec || 'avc1',
        framerate: vt.framerate || 60,
        chunks: unpacked,
      };
      this.callbacks.onFrameRecorded?.();
    } else if (data.videoTrack === null) {
      this.dvrVideoTrack = null;
    }

    if (
      data.audio &&
      data.audio.left instanceof Float32Array &&
      data.audio.right instanceof Float32Array &&
      data.audio.left.length > 0
    ) {
      this.dvrAudio = data.audio;
    } else if (data.audio === null) {
      this.dvrAudio = null;
    }

    if (typeof data.requestId === 'number' && data.requestId > 0) {
      const resolver = this.pendingSyncResolvers.get(data.requestId);
      if (resolver) {
        this.pendingSyncResolvers.delete(data.requestId);
        resolver();
      }
    } else if (this.firstSyncResolver) {
      const resolver = this.firstSyncResolver;
      this.firstSyncResolver = null;
      resolver();
    }
  }

  private mountRunnerIframe(options: { buildId: string; runnerUrl: string }): Promise<void> {
    return new Promise((resolve, reject) => {
      const runnerId = ++this.currentRunnerId;
      let settled = false;

      const targetUrl = new URL(options.runnerUrl);
      const urlOrigin = normalizeRunnerOrigin(targetUrl.origin);
      const expectedOrigin = this.trustedRunnerOrigin || urlOrigin;
      if (this.trustedRunnerOrigin && urlOrigin !== this.trustedRunnerOrigin) {
        reject(
          new Error(
            `[WasmRunner] Runner URL origin "${urlOrigin}" does not match trusted runnerOrigin "${this.trustedRunnerOrigin}".`
          )
        );
        return;
      }

      targetUrl.searchParams.set('runnerId', String(runnerId));
      targetUrl.searchParams.set('muted', this.muted ? '1' : '0');
      targetUrl.searchParams.set('captureIntervalMs', '16');
      targetUrl.searchParams.set('dvrDurationSec', '120');

      const iframe = document.createElement('iframe');
      iframe.className = 'wasm-runner-iframe';
      iframe.setAttribute('title', 'Ebitengine Playtest Viewport');
      iframe.src = targetUrl.toString();

      this.activeRunnerOrigin = expectedOrigin;

      const bootTimer = window.setTimeout(() => {
        if (!settled) {
          settled = true;
          this.callbacks.onStateChange?.('error');
          reject(
            new Error(
              `[WasmRunner] Timed out after ${BOOT_TIMEOUT_MS}ms waiting for runner iframe to initialize.`
            )
          );
        }
      }, BOOT_TIMEOUT_MS);

      const onMessage = (event: MessageEvent) => {
        if (!isTrustedRunnerMessageEvent(event, expectedOrigin, iframe.contentWindow)) {
          return;
        }
        const data = event.data as ChildMessage | null;
        if (!data || data.source !== 'playtest-runner-child' || data.runnerId !== runnerId) {
          return;
        }

        switch (data.type) {
          case 'READY': {
            this.running = true;
            this.callbacks.onStateChange?.('running');
            if (!settled) {
              settled = true;
              window.clearTimeout(bootTimer);
              resolve();
            }
            break;
          }

          case 'DVR_SYNC': {
            this.handleDvrSyncMessage(data);
            break;
          }

          case 'LOG': {
            const level = data.level || 'log';
            this.appendLog(level, data.text || '');
            break;
          }

          case 'PANIC': {
            const msg = data.message || 'Unknown Go WASM runtime error';
            this.appendLog('error', msg);
            this.callbacks.onPanic?.(msg, this.getConsoleLogs());
            if (!settled) {
              settled = true;
              window.clearTimeout(bootTimer);
              reject(new Error(msg));
            }
            break;
          }

          case 'TOGGLE_PAUSE': {
            this.togglePause();
            break;
          }

          case 'FOCUS_CHANGE': {
            const isFocused = Boolean(data.focused);
            this.focused = isFocused;
            this.callbacks.onFocusChange?.(isFocused);
            break;
          }
        }
      };

      this.activeMessageHandler = onMessage;
      window.addEventListener('message', onMessage);

      this.container.innerHTML = '';
      this.container.appendChild(iframe);
      this.iframe = iframe;
    });
  }

  public syncDvrFromChild(): Promise<void> {
    if (!this.running || !this.iframe?.contentWindow) {
      return Promise.resolve();
    }
    const requestId = ++this.dvrSyncSeq;
    return new Promise((resolve) => {
      const timer = window.setTimeout(() => {
        this.pendingSyncResolvers.delete(requestId);
        resolve();
      }, DVR_SYNC_TIMEOUT_MS);

      this.pendingSyncResolvers.set(requestId, () => {
        window.clearTimeout(timer);
        resolve();
      });

      this.postToChild({ type: 'REQUEST_DVR_SYNC', requestId });
    });
  }

  public captureImmediateFrame(): Promise<void> {
    if (!this.running) {
      return Promise.resolve();
    }
    return this.syncDvrFromChild();
  }

  public setPaused(paused: boolean): void {
    if (!this.running || this.paused === paused) {
      return;
    }
    this.paused = paused;
    this.postToChild({ type: 'SET_PAUSED', paused });
    this.callbacks.onPauseChange?.(paused);
    this.callbacks.onStateChange?.(paused ? 'paused' : 'running');
  }

  public togglePause(): boolean {
    if (!this.running) {
      return false;
    }
    this.setPaused(!this.paused);
    return this.paused;
  }

  public setMuted(muted: boolean): void {
    this.muted = muted;
    this.postToChild({ type: 'SET_MUTED', muted });
  }

  public toggleMuted(): boolean {
    this.setMuted(!this.muted);
    return this.muted;
  }

  public focus(): void {
    try {
      this.iframe?.contentWindow?.focus();
    } catch {
      // Cross-origin focus may be ignored depending on sandbox policy
    }
    this.postToChild({ type: 'FOCUS_GAME' });
  }

  public dispatchVirtualKey(
    code: string,
    key: string,
    type: 'keydown' | 'keyup'
  ): void {
    this.postToChild({
      type: 'DISPATCH_KEY',
      code,
      key,
      keyEventType: type,
    });
  }

  public destroy(): void {
    if (this.iframe?.contentWindow && this.activeRunnerOrigin) {
      try {
        this.postToChild({ type: 'TEARDOWN' });
      } catch {
        // Ignore postMessage errors if iframe is already detached
      }
    }
    if (this.activeMessageHandler) {
      window.removeEventListener('message', this.activeMessageHandler);
      this.activeMessageHandler = null;
    }
    for (const resolver of this.pendingSyncResolvers.values()) {
      resolver();
    }
    this.pendingSyncResolvers.clear();
    if (this.firstSyncResolver) {
      this.firstSyncResolver();
      this.firstSyncResolver = null;
    }
    this.running = false;
    this.paused = false;
    this.focused = false;
    this.activeRunnerOrigin = '';
    this.lastFrozenCanvas = null;
    this.dvrVideoTrack = null;
    this.dvrEncoderError = '';
    this.dvrAudio = null;
    if (this.iframe) {
      this.iframe.src = 'about:blank';
      this.iframe.remove();
      this.iframe = null;
    }
    this.container.innerHTML = '';
    this.callbacks.onFocusChange?.(false);
  }

  public appendLog(level: 'log' | 'warn' | 'error', rawLine: string): void {
    const timestamp = new Date().toISOString().slice(11, 23);
    const formatted = `[${timestamp}] [${level.toUpperCase()}] ${rawLine}`;
    this.consoleLogs.push(formatted);
    if (this.consoleLogs.length > MAX_LOG_LINES) {
      this.consoleLogs.splice(0, this.consoleLogs.length - MAX_LOG_LINES);
    }
    this.callbacks.onLog?.(level, formatted, this.getConsoleLogs());
  }
}
