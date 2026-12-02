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

import { detectActiveViewportBounds, type ViewportCropBounds } from '../engine/ViewportBounds.ts';
import { getH264CodecCandidates, LIVE_H264_PROFILES } from '../engine/H264Profiles.ts';
import {
  buildWasmFetchInit,
  computeBlitDestRect,
  parseRunnerBootstrapConfig,
  type RunnerBootstrapConfig,
  type RunnerChildMessage,
  type RunnerDecoderConfigRecord,
  type RunnerParentMessage,
  type RunnerTransferredAudioTrack,
  type RunnerTransferredFrame,
  type RunnerTransferredVideoTrack,
  type RunnerVideoChunkMeta,
} from './types.ts';

declare global {
  interface Window {
    __ACTIVE_GAME_CANVAS__?: HTMLCanvasElement;
    __PLAYTEST_PAUSED__?: boolean;
    __PLAYTEST_GET_DVR_FRAMES__?: () => EncodedChunkRecord[];
    webkitAudioContext?: typeof AudioContext;
    Go?: new () => {
      importObject: WebAssembly.Imports;
      run(instance: WebAssembly.Instance): Promise<void>;
    };
  }
}

interface EncodedChunkRecord {
  data: Uint8Array;
  type: 'key' | 'delta';
  timestampUs: number;
  durationUs: number;
}

interface DvrGop {
  startUs: number;
  endUs: number;
  decoderConfig: RunnerDecoderConfigRecord | null;
  chunks: EncodedChunkRecord[];
}

interface AudioChunkRecord {
  left: Float32Array;
  right: Float32Array;
  sampleRate: number;
  endTimestampMs: number;
}

interface TrackedAudioNode extends AudioNode {
  __playtestInternal?: boolean;
  __playtestTap?: ScriptProcessorNode;
}

interface TrackedAudioContext extends AudioContext {
  __playtestTapNode?: ScriptProcessorNode;
  __playtestSilentGain?: GainNode;
}

const TARGET_FPS = 60;
const MIN_FRAME_INTERVAL_MS = 15.0; // Locks 60Hz and 120Hz ProMotion displays to exact 60 FPS
const NOMINAL_FRAME_US = Math.round(1_000_000 / TARGET_FPS);
const KEYFRAME_INTERVAL = 30; // 0.5s GOPs for fast scrubbing and tight ring-buffer eviction
const MAX_DVR_CAPTURE_SEC = 120;
const MAX_AUDIO_SECONDS = MAX_DVR_CAPTURE_SEC + 2;

function toEvenClamped(val: number, maxVal: number): number {
  const cappedMax = maxVal >= 16 ? maxVal - (maxVal % 2) : Math.max(16, maxVal + (maxVal % 2));
  let v = Math.max(16, Math.round(val));
  if (v % 2 !== 0) {
    v = v + 1 <= cappedMax ? v + 1 : Math.max(16, v - 1);
  }
  return Math.min(cappedMax, Math.max(16, v));
}

function cloneBufferSource(src: AllowSharedBufferSource | undefined): Uint8Array | undefined {
  if (!src) return undefined;
  if (src instanceof ArrayBuffer) {
    return new Uint8Array(src.slice(0));
  }
  if (ArrayBuffer.isView(src)) {
    const view = new Uint8Array(src.buffer, src.byteOffset, src.byteLength);
    return view.slice();
  }
  return undefined;
}

function formatConsoleArgs(args: unknown[]): string {
  return args
    .map((a) => {
      if (typeof a === 'string') return a;
      if (a instanceof Error) return a.stack || a.message;
      try {
        return JSON.stringify(a);
      } catch {
        return String(a);
      }
    })
    .join(' ');
}

function bootRunner(): void {
  const cfgEl = document.getElementById('playtest-runner-config');
  if (!cfgEl?.textContent) {
    throw new Error('Missing #playtest-runner-config bootstrap element.');
  }
  const cfg: RunnerBootstrapConfig = parseRunnerBootstrapConfig(cfgEl.textContent);
  const runnerId = cfg.runnerId;

  let isMuted = cfg.initialMuted;
  let tornDown = false;
  let captureClockUs = 0;
  let lastCapturedRafMs = -1;

  function postToParent(
    payload: Omit<RunnerChildMessage, 'source' | 'runnerId'>,
    transfer?: Transferable[]
  ): void {
    if (window.parent && window.parent !== window) {
      const msg: RunnerChildMessage = {
        source: 'playtest-runner-child',
        runnerId,
        ...payload,
      };
      if (transfer && transfer.length > 0) {
        window.parent.postMessage(msg, '*', transfer);
      } else {
        window.parent.postMessage(msg, '*');
      }
    }
  }

  // 1. WebGL preserveDrawingBuffer: true Shim
  const origGetContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (
    this: HTMLCanvasElement,
    type: string,
    attrs?: Record<string, unknown>
  ): RenderingContext | null {
    if (type === 'webgl' || type === 'webgl2' || type === 'experimental-webgl') {
      attrs = { ...(attrs || {}), preserveDrawingBuffer: true };
      window.__ACTIVE_GAME_CANVAS__ = this;
    } else if (type === '2d' && !window.__ACTIVE_GAME_CANVAS__) {
      window.__ACTIVE_GAME_CANVAS__ = this;
    }
    return (origGetContext as (t: string, a?: unknown) => RenderingContext | null).call(
      this,
      type,
      attrs
    );
  } as typeof HTMLCanvasElement.prototype.getContext;

  // 2. WebAudio Context Tracker + Synchronized PCM Ring Buffer (fixed 122s capture window)
  const audioContexts: TrackedAudioContext[] = [];
  const audioChunks: AudioChunkRecord[] = [];
  let audioBufferedSamples = 0;

  function recordAudioChunk(leftArr: Float32Array, rightArr: Float32Array, sampleRate: number): void {
    if (tornDown || window.__PLAYTEST_PAUSED__ || isMuted || !sampleRate || leftArr.length === 0) {
      return;
    }
    const leftCopy = new Float32Array(leftArr);
    const rightCopy = new Float32Array(rightArr || leftArr);
    audioChunks.push({
      left: leftCopy,
      right: rightCopy,
      sampleRate,
      endTimestampMs: captureClockUs / 1000,
    });
    audioBufferedSamples += leftCopy.length;
    const maxSamples = Math.round(sampleRate * MAX_AUDIO_SECONDS);
    while (audioBufferedSamples > maxSamples && audioChunks.length > 0) {
      const evicted = audioChunks.shift()!;
      audioBufferedSamples -= evicted.left.length;
    }
  }

  function attachAudioCaptureTap(ctx: TrackedAudioContext): void {
    try {
      const dest = ctx.destination as TrackedAudioNode | undefined;
      if (!ctx || !dest || dest.__playtestTap) {
        return;
      }
      const tapNode = ctx.createScriptProcessor(2048, 2, 2) as ScriptProcessorNode & TrackedAudioNode;
      const silentGain = ctx.createGain() as GainNode & TrackedAudioNode;
      silentGain.gain.value = 0;
      tapNode.__playtestInternal = true;
      silentGain.__playtestInternal = true;
      tapNode.onaudioprocess = (ev) => {
        const inBuf = ev.inputBuffer;
        if (!inBuf || inBuf.length === 0) return;
        const left = inBuf.getChannelData(0);
        const right = inBuf.numberOfChannels > 1 ? inBuf.getChannelData(1) : left;
        recordAudioChunk(left, right, ctx.sampleRate || 44100);
      };
      tapNode.connect(silentGain);
      silentGain.connect(ctx.destination);
      dest.__playtestTap = tapNode;
      ctx.__playtestTapNode = tapNode;
      ctx.__playtestSilentGain = silentGain;
    } catch {
      // Ignore audio tap setup errors if runtime restricts ScriptProcessorNode
    }
  }

  if (typeof AudioNode !== 'undefined' && AudioNode.prototype && typeof AudioNode.prototype.connect === 'function') {
    const origConnect = AudioNode.prototype.connect as (...args: unknown[]) => unknown;
    (AudioNode.prototype as unknown as { connect: (...args: unknown[]) => unknown }).connect = function (
      this: TrackedAudioNode,
      ...args: unknown[]
    ) {
      const destination = args[0] as TrackedAudioNode | undefined;
      const res = origConnect.apply(this, args);
      if (
        !this.__playtestInternal &&
        destination &&
        destination.__playtestTap &&
        destination.__playtestTap !== this
      ) {
        try {
          origConnect.call(this, destination.__playtestTap);
        } catch {
          // Ignore secondary tap channel mismatch
        }
      }
      return res;
    };
  }

  const OrigAudioContext = window.AudioContext || window.webkitAudioContext;
  if (OrigAudioContext) {
    const WrappedAudioContext = function (this: unknown, ...args: ConstructorParameters<typeof AudioContext>) {
      const ctx = new OrigAudioContext(...args) as TrackedAudioContext;
      audioContexts.push(ctx);
      attachAudioCaptureTap(ctx);
      if (isMuted || window.__PLAYTEST_PAUSED__) {
        ctx.suspend().catch(() => {});
      }
      return ctx;
    } as unknown as typeof AudioContext;
    WrappedAudioContext.prototype = OrigAudioContext.prototype;
    window.AudioContext = WrappedAudioContext;
    if (window.webkitAudioContext) {
      window.webkitAudioContext = WrappedAudioContext;
    }
  }

  function buildDvrAudioTransfer(transfer: Transferable[]): RunnerTransferredAudioTrack | null {
    if (audioChunks.length === 0) {
      return null;
    }
    const sampleRate = audioChunks[audioChunks.length - 1].sampleRate || 44100;
    let total = 0;
    for (let i = 0; i < audioChunks.length; i++) {
      if (audioChunks[i].sampleRate === sampleRate) {
        total += audioChunks[i].left.length;
      }
    }
    if (total === 0) {
      return null;
    }
    const left = new Float32Array(total);
    const right = new Float32Array(total);
    let offset = 0;
    let maxAbs = 0;
    for (let i = 0; i < audioChunks.length; i++) {
      const ch = audioChunks[i];
      if (ch.sampleRate !== sampleRate) continue;
      left.set(ch.left, offset);
      right.set(ch.right, offset);
      for (let j = 0; j < ch.left.length; j += 16) {
        const al = Math.abs(ch.left[j]);
        const ar = Math.abs(ch.right[j]);
        if (al > maxAbs) maxAbs = al;
        if (ar > maxAbs) maxAbs = ar;
      }
      offset += ch.left.length;
    }
    if (maxAbs < 1e-5) {
      return null;
    }
    const endTs = audioChunks[audioChunks.length - 1].endTimestampMs;
    const startTs = endTs - (total / sampleRate) * 1000;
    transfer.push(left.buffer, right.buffer);
    return {
      left,
      right,
      sampleRate,
      startTimestampMs: startTs,
      endTimestampMs: endTs,
    };
  }

  function syncAudioState(): void {
    const shouldSuspend = tornDown || isMuted || Boolean(window.__PLAYTEST_PAUSED__);
    for (let i = 0; i < audioContexts.length; i++) {
      const ctx = audioContexts[i];
      if (ctx.state === 'closed') continue;
      if (shouldSuspend && ctx.state === 'running') {
        ctx.suspend().catch(() => {});
      } else if (!shouldSuspend && ctx.state === 'suspended') {
        ctx.resume().catch(() => {});
      }
    }
  }

  // 3. PS4-Style Live 60 FPS Hardware WebCodecs H.264 GOP Ring Buffer (fixed 120s window)
  let dvrGops: DvrGop[] = [];
  let liveEncoder: VideoEncoder | null = null;
  let encoderInitPromise: Promise<void> | null = null;
  let encoderGeneration = 0;
  let encoderErrorMsg = '';
  let activeEncWidth = 0;
  let activeEncHeight = 0;
  let activeEncCodec = '';
  let latestDecoderConfig: RunnerDecoderConfigRecord | null = null;
  let framesSinceKey = 0;
  let forceNextKeyFrame = true;

  let activeCrop: ViewportCropBounds | null = null;
  let activeCropLocked = false;
  let cropProbeCanvas: HTMLCanvasElement | null = null;
  let cropProbeCtx: CanvasRenderingContext2D | null = null;
  let cropBlitCanvas: OffscreenCanvas | HTMLCanvasElement | null = null;
  let cropBlitCtx: OffscreenCanvasRenderingContext2D | CanvasRenderingContext2D | null = null;
  let cropProbeFrames = 0;
  let lastCanvasW = 0;
  let lastCanvasH = 0;

  function detectActiveCrop(canvas: HTMLCanvasElement): { crop: ViewportCropBounds; found: boolean } {
    const w = canvas.width;
    const h = canvas.height;
    const fullCrop: ViewportCropBounds = {
      x: 0,
      y: 0,
      width: toEvenClamped(w, w),
      height: toEvenClamped(h, h),
    };
    if (w < 16 || h < 16) {
      return { crop: fullCrop, found: false };
    }
    if (!cropProbeCanvas) {
      cropProbeCanvas = document.createElement('canvas');
      cropProbeCtx = cropProbeCanvas.getContext('2d', { willReadFrequently: true });
    }
    if (!cropProbeCtx) {
      return { crop: fullCrop, found: true };
    }
    if (cropProbeCanvas.width !== w || cropProbeCanvas.height !== h) {
      cropProbeCanvas.width = w;
      cropProbeCanvas.height = h;
    }
    cropProbeCtx.clearRect(0, 0, w, h);
    cropProbeCtx.drawImage(canvas, 0, 0, w, h);
    const rgba = cropProbeCtx.getImageData(0, 0, w, h).data;

    const lastIdx = (w * h - 1) * 4;
    const useAlphaMask = rgba[3] === 0 || rgba[lastIdx + 3] === 0;
    const bounds = detectActiveViewportBounds(rgba, w, h);

    // Check if canvas is still blank (uniform corner pixel)
    const isFullCanvas = bounds.x === 0 && bounds.y === 0 && bounds.width === w && bounds.height === h;
    if (isFullCanvas) {
      let hasNonBg = false;
      for (let i = 0; i < rgba.length; i += 64) {
        if (rgba[i + 3] > 16 && (rgba[i] !== rgba[0] || rgba[i + 1] !== rgba[1] || rgba[i + 2] !== rgba[2])) {
          hasNonBg = true;
          break;
        }
      }
      if (!hasNonBg) {
        return { crop: fullCrop, found: false };
      }
    }

    // For opaque canvases without alpha letterbox bars, only crop true letterbox/pillarbox
    // (at least one axis spans full canvas) so dark intro logos never lock a tiny crop.
    if (!useAlphaMask && bounds.width < w - 8 && bounds.height < h - 8) {
      return { crop: fullCrop, found: false };
    }

    const cropW = toEvenClamped(bounds.width, w);
    const cropH = toEvenClamped(bounds.height, h);
    const cropX = Math.max(0, Math.min(bounds.x, w - cropW));
    const cropY = Math.max(0, Math.min(bounds.y, h - cropH));
    return { crop: { x: cropX, y: cropY, width: cropW, height: cropH }, found: true };
  }

  function ensureActiveCrop(canvas: HTMLCanvasElement): ViewportCropBounds {
    if (canvas.width !== lastCanvasW || canvas.height !== lastCanvasH) {
      lastCanvasW = canvas.width;
      lastCanvasH = canvas.height;
      activeCropLocked = false;
      activeCrop = null;
      cropProbeFrames = 0;
    }
    if (activeCropLocked && activeCrop) {
      return activeCrop;
    }
    if (!activeCrop || cropProbeFrames % 15 === 0) {
      const probe = detectActiveCrop(canvas);
      activeCrop = probe.crop;
      if (probe.found || cropProbeFrames >= 120) {
        activeCropLocked = true;
      }
    }
    cropProbeFrames++;
    return activeCrop;
  }

  function ensureCropBlitCanvas(
    w: number,
    h: number
  ): OffscreenCanvasRenderingContext2D | CanvasRenderingContext2D | null {
    if (!cropBlitCanvas) {
      if (typeof OffscreenCanvas === 'function') {
        cropBlitCanvas = new OffscreenCanvas(w, h);
        cropBlitCtx = cropBlitCanvas.getContext('2d');
      } else {
        cropBlitCanvas = document.createElement('canvas');
        cropBlitCanvas.width = w;
        cropBlitCanvas.height = h;
        cropBlitCtx = cropBlitCanvas.getContext('2d');
      }
    }
    if (cropBlitCanvas.width !== w || cropBlitCanvas.height !== h) {
      cropBlitCanvas.width = w;
      cropBlitCanvas.height = h;
    }
    if (cropBlitCtx) {
      cropBlitCtx.imageSmoothingEnabled = false;
    }
    return cropBlitCtx;
  }

  async function selectLiveH264Config(width: number, height: number): Promise<VideoEncoderConfig> {
    const bitrate = Math.round(Math.max(3_000_000, Math.min(10_000_000, width * height * TARGET_FPS * 0.1)));
    const codecs = getH264CodecCandidates(width, height, TARGET_FPS, LIVE_H264_PROFILES);
    const accelModes: HardwareAcceleration[] = ['prefer-hardware', 'no-preference'];
    for (const accel of accelModes) {
      for (const codec of codecs) {
        const candidate: VideoEncoderConfig = {
          codec,
          width,
          height,
          bitrate,
          framerate: TARGET_FPS,
          latencyMode: 'realtime',
          hardwareAcceleration: accel,
          avc: { format: 'avc' },
        };
        try {
          const support = await VideoEncoder.isConfigSupported(candidate);
          if (support?.supported) {
            return { ...(support.config || candidate), avc: { format: 'avc' } };
          }
        } catch {
          // Try next codec candidate
        }
      }
    }
    throw new Error(`No supported H.264 60 FPS VideoEncoder config for ${width}x${height}`);
  }

  function evictOldGops(): void {
    if (dvrGops.length <= 2) return;
    const lastGop = dvrGops[dvrGops.length - 1];
    const newestUs = lastGop.endUs;
    const maxSpanUs = (MAX_DVR_CAPTURE_SEC + 1.0) * 1_000_000;
    while (dvrGops.length > 2 && newestUs - dvrGops[0].startUs > maxSpanUs) {
      dvrGops.shift();
    }
  }

  function resetLiveEncoder(clearBuffer: boolean): void {
    encoderGeneration++;
    if (liveEncoder) {
      try {
        if (liveEncoder.state !== 'closed') {
          liveEncoder.close();
        }
      } catch {
        // Ignore close error
      }
      liveEncoder = null;
    }
    encoderInitPromise = null;
    if (clearBuffer) {
      activeEncWidth = 0;
      activeEncHeight = 0;
      activeEncCodec = '';
      latestDecoderConfig = null;
      dvrGops = [];
    }
    framesSinceKey = 0;
    forceNextKeyFrame = true;
  }

  function ensureLiveEncoder(width: number, height: number): void {
    if (tornDown) return;
    if (typeof VideoEncoder === 'undefined' || typeof VideoFrame === 'undefined') {
      if (!encoderErrorMsg) {
        encoderErrorMsg = 'WebCodecs VideoEncoder is unavailable; cannot record 60 FPS H.264 DVR.';
        console.error('[Playtest DVR] ' + encoderErrorMsg);
      }
      return;
    }

    // Lock DVR encoder resolution for the lifetime of this game session so UI chrome
    // changes (Zone 2 pause bar, Zone 4 textarea growth, Attached banner, or side pane
    // resizing) never tear down VideoEncoder or wipe the rolling 120s GOP ring buffer.
    const targetWidth = activeEncWidth > 0 ? activeEncWidth : width;
    const targetHeight = activeEncHeight > 0 ? activeEncHeight : height;

    if (liveEncoder && liveEncoder.state === 'configured') {
      return;
    }
    if (encoderInitPromise) {
      return;
    }

    resetLiveEncoder(false);
    const gen = encoderGeneration;
    activeEncWidth = targetWidth;
    activeEncHeight = targetHeight;
    encoderErrorMsg = '';

    encoderInitPromise = (async () => {
      try {
        const config = await selectLiveH264Config(targetWidth, targetHeight);
        if (gen !== encoderGeneration || tornDown) return;
        activeEncCodec = config.codec;
        const enc = new VideoEncoder({
          output: (chunk, meta) => {
            if (gen !== encoderGeneration || tornDown) return;
            if (meta?.decoderConfig) {
              latestDecoderConfig = {
                codec: meta.decoderConfig.codec || activeEncCodec,
                codedWidth: meta.decoderConfig.codedWidth || activeEncWidth,
                codedHeight: meta.decoderConfig.codedHeight || activeEncHeight,
                description: cloneBufferSource(meta.decoderConfig.description),
              };
            }
            const bytes = new Uint8Array(chunk.byteLength);
            chunk.copyTo(bytes);
            const chunkDurUs = chunk.duration && chunk.duration > 0 ? chunk.duration : NOMINAL_FRAME_US;
            const rec: EncodedChunkRecord = {
              data: bytes,
              type: chunk.type === 'key' ? 'key' : 'delta',
              timestampUs: chunk.timestamp,
              durationUs: chunkDurUs,
            };
            if (rec.type === 'key') {
              dvrGops.push({
                startUs: rec.timestampUs,
                endUs: rec.timestampUs + chunkDurUs,
                decoderConfig: latestDecoderConfig,
                chunks: [rec],
              });
              evictOldGops();
            } else if (dvrGops.length > 0) {
              const curGop = dvrGops[dvrGops.length - 1];
              curGop.chunks.push(rec);
              curGop.endUs = rec.timestampUs + chunkDurUs;
              evictOldGops();
            }
          },
          error: (err) => {
            if (gen !== encoderGeneration) return;
            encoderErrorMsg = err instanceof Error ? err.message : String(err);
            console.error('[Playtest DVR] Hardware VideoEncoder error:', encoderErrorMsg);
            resetLiveEncoder(false);
          },
        });
        enc.configure(config);
        if (gen !== encoderGeneration || tornDown) {
          try {
            enc.close();
          } catch {
            // Ignore close error
          }
          return;
        }
        liveEncoder = enc;
        forceNextKeyFrame = true;
      } catch (err) {
        if (gen !== encoderGeneration) return;
        encoderErrorMsg = err instanceof Error ? err.message : String(err);
        console.error('[Playtest DVR] Failed to initialize 60 FPS VideoEncoder:', encoderErrorMsg);
      } finally {
        if (gen === encoderGeneration) {
          encoderInitPromise = null;
        }
      }
    })();
  }

  window.__PLAYTEST_GET_DVR_FRAMES__ = (): EncodedChunkRecord[] => {
    const out: EncodedChunkRecord[] = [];
    for (const gop of dvrGops) {
      for (const chunk of gop.chunks) {
        out.push(chunk);
      }
    }
    return out;
  };

  function captureLiveVideoFrame(timestampMs: number, force: boolean): void {
    if (tornDown) return;
    if (!force && lastCapturedRafMs >= 0 && timestampMs - lastCapturedRafMs < MIN_FRAME_INTERVAL_MS) {
      return;
    }

    const canvas = window.__ACTIVE_GAME_CANVAS__ || document.querySelector('canvas');
    if (!canvas || canvas.width < 16 || canvas.height < 16) {
      return;
    }

    const crop = ensureActiveCrop(canvas);
    ensureLiveEncoder(crop.width, crop.height);
    if (!liveEncoder || liveEncoder.state !== 'configured') {
      return;
    }
    if (liveEncoder.encodeQueueSize > 8) {
      return;
    }

    let deltaUs = NOMINAL_FRAME_US;
    if (lastCapturedRafMs >= 0) {
      const rawDeltaUs = Math.round((timestampMs - lastCapturedRafMs) * 1000);
      if (rawDeltaUs >= 4_000 && rawDeltaUs <= 100_000) {
        deltaUs = rawDeltaUs;
      }
    }
    lastCapturedRafMs = timestampMs;
    captureClockUs += deltaUs;

    const targetW = activeEncWidth;
    const targetH = activeEncHeight;
    const needsCropBlit =
      crop.x !== 0 ||
      crop.y !== 0 ||
      crop.width !== targetW ||
      crop.height !== targetH ||
      canvas.width !== targetW ||
      canvas.height !== targetH;

    let frameSource: CanvasImageSource = canvas;
    if (needsCropBlit) {
      const bCtx = ensureCropBlitCanvas(targetW, targetH);
      if (!bCtx || !cropBlitCanvas) return;
      bCtx.fillStyle = '#090D16';
      bCtx.fillRect(0, 0, targetW, targetH);
      const { dx, dy, dw, dh } = computeBlitDestRect(crop.width, crop.height, targetW, targetH);
      bCtx.drawImage(canvas, crop.x, crop.y, crop.width, crop.height, dx, dy, dw, dh);
      frameSource = cropBlitCanvas;
    }

    let vf: VideoFrame | null = null;
    try {
      vf = new VideoFrame(frameSource, {
        timestamp: captureClockUs,
        duration: deltaUs,
      });
      const isKey = forceNextKeyFrame || framesSinceKey >= KEYFRAME_INTERVAL;
      liveEncoder.encode(vf, { keyFrame: isKey });
      forceNextKeyFrame = false;
      framesSinceKey = isKey ? 1 : framesSinceKey + 1;
    } catch {
      // Ignore transient frame encode error
    } finally {
      if (vf) {
        try {
          vf.close();
        } catch {
          // Ignore close error
        }
      }
    }
  }

  async function flushLiveEncoder(): Promise<void> {
    if (encoderInitPromise) {
      try {
        await encoderInitPromise;
      } catch {
        // Ignore init error
      }
    }
    if (
      liveEncoder &&
      liveEncoder.state === 'configured' &&
      (framesSinceKey > 0 || liveEncoder.encodeQueueSize > 0)
    ) {
      try {
        await liveEncoder.flush();
        forceNextKeyFrame = true;
      } catch {
        // Ignore flush error
      }
    }
  }

  async function sendDvrSyncToParent(requestId: number): Promise<void> {
    if (tornDown) return;
    await flushLiveEncoder();

    const transfer: Transferable[] = [];
    let liveFrame: RunnerTransferredFrame | null = null;
    const activeCanvas = window.__ACTIVE_GAME_CANVAS__ || document.querySelector('canvas');
    if (activeCanvas && activeCanvas.width >= 16 && activeCanvas.height >= 16 && typeof createImageBitmap === 'function') {
      try {
        const crop = ensureActiveCrop(activeCanvas);
        const liveBitmap =
          crop.x !== 0 || crop.y !== 0 || crop.width !== activeCanvas.width || crop.height !== activeCanvas.height
            ? await createImageBitmap(activeCanvas, crop.x, crop.y, crop.width, crop.height)
            : await createImageBitmap(activeCanvas);
        transfer.push(liveBitmap);
        liveFrame = {
          bitmap: liveBitmap,
          width: liveBitmap.width,
          height: liveBitmap.height,
        };
      } catch {
        // Ignore live frame bitmap error
      }
    }

    let videoTrack: RunnerTransferredVideoTrack | null = null;
    if (dvrGops.length > 0 && activeEncWidth > 0 && activeEncHeight > 0) {
      let totalBytes = 0;
      let totalChunks = 0;
      for (const gop of dvrGops) {
        for (const ch of gop.chunks) {
          totalBytes += ch.data.byteLength;
          totalChunks++;
        }
      }
      if (totalChunks > 0 && totalBytes > 0) {
        const slab = new Uint8Array(totalBytes);
        const chunks: RunnerVideoChunkMeta[] = new Array(totalChunks);
        const decoderConfigs: RunnerDecoderConfigRecord[] = [];
        const configMap = new Map<RunnerDecoderConfigRecord, number>();

        let byteOffset = 0;
        let chunkIdx = 0;
        for (const gop of dvrGops) {
          let configIdx = -1;
          if (gop.decoderConfig) {
            const existing = configMap.get(gop.decoderConfig);
            if (existing !== undefined) {
              configIdx = existing;
            } else {
              configIdx = decoderConfigs.length;
              configMap.set(gop.decoderConfig, configIdx);
              const descCopy = gop.decoderConfig.description
                ? gop.decoderConfig.description.slice()
                : undefined;
              if (descCopy) {
                transfer.push(descCopy.buffer);
              }
              decoderConfigs.push({
                codec: gop.decoderConfig.codec,
                codedWidth: gop.decoderConfig.codedWidth,
                codedHeight: gop.decoderConfig.codedHeight,
                description: descCopy,
              });
            }
          }

          for (let c = 0; c < gop.chunks.length; c++) {
            const ch = gop.chunks[c];
            slab.set(ch.data, byteOffset);
            chunks[chunkIdx++] = {
              offset: byteOffset,
              byteLength: ch.data.byteLength,
              type: ch.type,
              timestampUs: ch.timestampUs,
              durationUs: ch.durationUs,
              configIdx: c === 0 ? configIdx : -1,
            };
            byteOffset += ch.data.byteLength;
          }
        }

        transfer.push(slab.buffer);
        videoTrack = {
          width: activeEncWidth,
          height: activeEncHeight,
          codec: activeEncCodec,
          framerate: TARGET_FPS,
          slab,
          chunks,
          decoderConfigs,
        };
      }
    }

    const dvrAudio = buildDvrAudioTransfer(transfer);

    postToParent(
      {
        type: 'DVR_SYNC',
        requestId: requestId || 0,
        liveFrame,
        videoTrack,
        audio: dvrAudio,
        encoderError: encoderErrorMsg || undefined,
      },
      transfer
    );
  }

  function performTeardown(): void {
    tornDown = true;
    window.__PLAYTEST_PAUSED__ = true;
    resetLiveEncoder(true);
    audioChunks.length = 0;
    audioBufferedSamples = 0;
    for (const ctx of audioContexts) {
      try {
        if (ctx.state !== 'closed') {
          void ctx.close().catch(() => {});
        }
      } catch {
        // Ignore close error
      }
    }
    audioContexts.length = 0;
  }

  // 4. requestAnimationFrame Pause & Live 60 FPS Hardware DVR Hook
  window.__PLAYTEST_PAUSED__ = false;
  const pausedCallbacks: FrameRequestCallback[] = [];
  const origRAF = window.requestAnimationFrame.bind(window);

  window.requestAnimationFrame = (callback: FrameRequestCallback): number => {
    return origRAF((timestamp) => {
      if (tornDown) {
        return;
      }
      if (window.__PLAYTEST_PAUSED__) {
        pausedCallbacks.push(callback);
        return;
      }
      callback(timestamp);
      captureLiveVideoFrame(timestamp, false);
    });
  };

  // 5. Console & Go Panic Ring Buffer Hook
  const origLog = console.log.bind(console);
  const origWarn = console.warn.bind(console);
  const origError = console.error.bind(console);

  console.log = (...args: unknown[]) => {
    origLog(...args);
    const text = formatConsoleArgs(args);
    postToParent({ type: 'LOG', level: 'log', text });
    if (text.startsWith('panic:') || text.includes('runtime error:')) {
      postToParent({ type: 'PANIC', message: text });
    }
  };

  console.warn = (...args: unknown[]) => {
    origWarn(...args);
    postToParent({ type: 'LOG', level: 'warn', text: formatConsoleArgs(args) });
  };

  console.error = (...args: unknown[]) => {
    origError(...args);
    const text = formatConsoleArgs(args);
    postToParent({ type: 'LOG', level: 'error', text });
    if (text.startsWith('panic:') || text.includes('runtime error:')) {
      postToParent({ type: 'PANIC', message: text });
    }
  };

  window.addEventListener('error', (e) => {
    const msg = e.error ? e.error.stack || e.error.message : e.message;
    postToParent({ type: 'PANIC', message: 'Uncaught WASM Error: ' + msg });
  });

  window.addEventListener('unhandledrejection', (e) => {
    const reason = e.reason as Error | unknown;
    const msg =
      reason instanceof Error
        ? reason.stack || reason.message
        : reason
          ? String(reason)
          : 'Unknown rejection';
    postToParent({ type: 'PANIC', message: 'Unhandled WASM Rejection: ' + msg });
  });

  // 6. Capture-Phase Hotkey & Scroll-Lock Listener
  window.addEventListener(
    'keydown',
    (e) => {
      if (e.code === 'F8' || e.code === 'Backquote') {
        e.preventDefault();
        e.stopPropagation();
        if (!window.__PLAYTEST_PAUSED__) {
          captureLiveVideoFrame(performance.now(), true);
          lastCapturedRafMs = -1;
          forceNextKeyFrame = true;
          void sendDvrSyncToParent(0);
        }
        postToParent({ type: 'TOGGLE_PAUSE' });
        return;
      }
      if (
        e.code === 'Space' ||
        e.code === 'ArrowUp' ||
        e.code === 'ArrowDown' ||
        e.code === 'ArrowLeft' ||
        e.code === 'ArrowRight' ||
        e.code === 'Tab'
      ) {
        e.preventDefault();
      }
    },
    { capture: true }
  );

  // 7. Focus & Audio Unlock Tracking
  window.addEventListener('focus', () => {
    postToParent({ type: 'FOCUS_CHANGE', focused: true });
    syncAudioState();
  });
  window.addEventListener('blur', () => {
    postToParent({ type: 'FOCUS_CHANGE', focused: false });
  });
  window.addEventListener(
    'pointerdown',
    () => {
      window.focus();
      document.body.focus();
      const canvas = window.__ACTIVE_GAME_CANVAS__ || document.querySelector('canvas');
      if (canvas && typeof canvas.focus === 'function') {
        canvas.focus();
      }
      postToParent({ type: 'FOCUS_CHANGE', focused: true });
      syncAudioState();
    },
    { capture: true }
  );

  // 8. Parent Message Receiver
  window.addEventListener('message', (event: MessageEvent) => {
    const msg = event.data as RunnerParentMessage | null;
    if (!msg || msg.source !== 'playtest-runner-parent' || msg.runnerId !== runnerId) {
      return;
    }

    switch (msg.type) {
      case 'TEARDOWN': {
        performTeardown();
        return;
      }

      case 'SET_PAUSED': {
        const nextPaused = Boolean(msg.paused);
        const wasPaused = Boolean(window.__PLAYTEST_PAUSED__);
        window.__PLAYTEST_PAUSED__ = nextPaused;
        syncAudioState();
        if (nextPaused && !wasPaused) {
          if (lastCapturedRafMs >= 0) {
            captureLiveVideoFrame(performance.now(), true);
          }
          lastCapturedRafMs = -1;
          forceNextKeyFrame = true;
          void sendDvrSyncToParent(msg.requestId || 0);
        }
        if (wasPaused && !nextPaused) {
          lastCapturedRafMs = -1;
          forceNextKeyFrame = true;
          if (pausedCallbacks.length > 0) {
            const pending = pausedCallbacks.splice(0, pausedCallbacks.length);
            origRAF((ts) => {
              for (const cb of pending) {
                cb(ts);
              }
              captureLiveVideoFrame(ts, false);
            });
          }
        }
        return;
      }

      case 'SET_MUTED': {
        isMuted = Boolean(msg.muted);
        syncAudioState();
        return;
      }

      case 'SET_DVR_CONFIG': {
        // Capture buffer remains pinned at MAX_DVR_CAPTURE_SEC (120s); export slices on demand.
        return;
      }

      case 'CAPTURE_NOW':
      case 'REQUEST_DVR_SYNC': {
        if (!window.__PLAYTEST_PAUSED__) {
          captureLiveVideoFrame(performance.now(), true);
        }
        void sendDvrSyncToParent(msg.requestId || 0);
        return;
      }

      case 'DISPATCH_KEY': {
        const code = msg.code || 'Space';
        const key = msg.key || ' ';
        const type = msg.keyEventType || 'keydown';
        const keyCodeMap: Record<string, number> = {
          ArrowUp: 38,
          ArrowDown: 40,
          ArrowLeft: 37,
          ArrowRight: 39,
          Space: 32,
          KeyW: 87,
          KeyA: 65,
          KeyS: 83,
          KeyD: 68,
          KeyZ: 90,
          KeyX: 88,
          Enter: 13,
        };
        const keyCode = keyCodeMap[code] || key.toUpperCase().charCodeAt(0) || 0;
        const ev = new KeyboardEvent(type, {
          code,
          key,
          keyCode,
          which: keyCode,
          bubbles: true,
          cancelable: true,
        });
        const canvas = window.__ACTIVE_GAME_CANVAS__ || document.querySelector('canvas');
        if (canvas) {
          canvas.focus();
          canvas.dispatchEvent(ev);
        } else {
          window.dispatchEvent(ev);
        }
        return;
      }

      case 'FOCUS_GAME': {
        window.focus();
        document.body.focus();
        const canvas = window.__ACTIVE_GAME_CANVAS__ || document.querySelector('canvas');
        if (canvas && typeof canvas.focus === 'function') {
          canvas.focus();
        }
        postToParent({ type: 'FOCUS_CHANGE', focused: true });
        syncAudioState();
        return;
      }
    }
  });

  window.addEventListener('pagehide', () => {
    performTeardown();
  });

  // 9. Boot Demo Calibration Scene or Authenticated Go WASM Binary
  void (async () => {
    if (cfg.demoMode) {
      const canvas = document.createElement('canvas');
      canvas.width = 640;
      canvas.height = 360;
      document.body.appendChild(canvas);
      const ctx = canvas.getContext('2d');
      if (!ctx) return;
      const keys: Record<string, boolean> = {};
      window.addEventListener('keydown', (e) => {
        keys[e.code] = true;
      });
      window.addEventListener('keyup', (e) => {
        keys[e.code] = false;
      });
      let playerX = 140;
      let playerY = 230;
      let velY = 0;
      console.log('[Playtest Calibration Scene] Ready (640x360 @ 60fps).');
      postToParent({ type: 'READY' });
      const step = () => {
        if (keys.ArrowLeft || keys.KeyA) playerX = Math.max(24, playerX - 3.5);
        if (keys.ArrowRight || keys.KeyD) playerX = Math.min(616, playerX + 3.5);
        if ((keys.Space || keys.ArrowUp || keys.KeyW) && playerY >= 230) velY = -9.5;
        playerY += velY;
        if (playerY < 230) velY += 0.48;
        else {
          playerY = 230;
          velY = 0;
        }
        ctx.fillStyle = '#0F172A';
        ctx.fillRect(0, 0, 640, 360);
        ctx.fillStyle = '#1E293B';
        ctx.fillRect(0, 262, 640, 98);
        ctx.fillStyle = '#22C55E';
        ctx.fillRect(playerX - 16, playerY - 32, 32, 32);
        window.requestAnimationFrame(step);
      };
      window.requestAnimationFrame(step);
      return;
    }

    if (typeof window.Go !== 'function') {
      postToParent({
        type: 'PANIC',
        message: 'Go WASM runtime (window.Go) was not defined by wasm_exec.js.',
      });
      return;
    }

    try {
      const go = new window.Go();
      const wasmFetchOpts = buildWasmFetchInit(cfg);
      let result: WebAssembly.WebAssemblyInstantiatedSource;
      if (typeof WebAssembly.instantiateStreaming === 'function') {
        result = await WebAssembly.instantiateStreaming(
          fetch(cfg.wasmBinaryUrl, wasmFetchOpts),
          go.importObject
        );
      } else {
        const res = await fetch(cfg.wasmBinaryUrl, wasmFetchOpts);
        if (!res.ok) {
          throw new Error(`Failed to fetch WASM binary (HTTP ${res.status})`);
        }
        const wasmBytes = await res.arrayBuffer();
        result = await WebAssembly.instantiate(wasmBytes, go.importObject);
      }
      postToParent({ type: 'READY' });
      await go.run(result.instance);
    } catch (err) {
      const errMsg = err instanceof Error ? err.stack || err.message : String(err);
      postToParent({
        type: 'PANIC',
        message: 'Failed to instantiate or run Go WASM binary: ' + errMsg,
      });
    }
  })();
}

bootRunner();
