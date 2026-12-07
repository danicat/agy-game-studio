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
  getWorkspacePath,
  setWorkspacePath,
  onWorkspaceChange,
  setCaptureUploadConfig,
  clearCaptureUploadConfig,
  clearAttachedChatContext,
  fetchPlaytestSessionState,
  buildWasm,
  sendBugToChat,
  attachBugToChat,
  downloadCaptureFile,
  sendBuildErrorToChat,
  attachBuildErrorToChat,
  sendStudioErrorToChat,
  savePreferences,
  reloadMcpServer,
  type BuildWasmFailure,
  type EnvStatus,
  type MCPConfigUpdate,
  type MCPConfigView,
  type OpenPlaytestPayload,
  type PlaytestStatePayload,
} from '../utils/api.ts';
import {
  getHostCapabilities,
  getThemePreference,
  normalizeThemePreference,
  requestPlaytestDisplayMode,
  setThemePreference,
  type PlaytestHostCapabilities,
  type StudioThemePreference,
} from '../utils/mcpApp.ts';
import {
  BugAnnotator,
  QA_COLOR_SWATCHES,
  type AnnotationTool,
} from '../engine/BugAnnotator.ts';
import { WasmRunner } from '../engine/WasmRunner.ts';
import { detectActiveViewportBounds } from '../engine/ViewportBounds.ts';
import {
  encodeMp4Video,
  exportDvrVideoTrackToMp4,
  computeVideoExportLayout,
  H264FrameScrubber,
  type Mp4FrameInput,
} from '../engine/Mp4Encoder.ts';
import { openStudioProjectModal, openStudioSettingsDialog } from './StudioModals.ts';
import { ICONS, renderBrandLogoSvg } from './icons.ts';

function escapeHtmlStatic(str: string): string {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

export class StudioNotifier {
  private static container: HTMLElement | null = null;
  private static errorLogSink: ((line: string) => void) | null = null;
  private static recoveryHandler: (() => Promise<void> | void) | null = null;

  public static setErrorLogSink(sink: ((line: string) => void) | null): void {
    this.errorLogSink = sink;
  }

  public static setRecoveryHandler(handler: (() => Promise<void> | void) | null): void {
    this.recoveryHandler = handler;
  }

  private static emitErrorLog(message: string, detail?: string): void {
    const line =
      detail && detail.trim() && detail.trim() !== message.trim()
        ? `${message}: ${detail.trim()}`
        : message;
    this.errorLogSink?.(line);
  }

  private static canSendErrorToChat(): boolean {
    return getHostCapabilities().canMessage;
  }

  private static getContainer(): HTMLElement {
    if (!this.container) {
      const existing = document.getElementById('toast-live-region');
      if (existing) {
        this.container = existing;
      } else {
        this.container = document.createElement('div');
        this.container.id = 'toast-live-region';
        this.container.className = 'notification-container';
        this.container.setAttribute('role', 'status');
        this.container.setAttribute('aria-live', 'polite');
        this.container.setAttribute('aria-atomic', 'false');
        document.body.appendChild(this.container);
      }
    }
    return this.container;
  }

  public static show(
    message: string,
    type: 'info' | 'success' | 'error' = 'info',
    duration = 4000,
    detail?: string
  ): () => void {
    const container = this.getContainer();
    const toast = document.createElement('div');
    toast.className = `notification-toast toast-${type}`;

    const icon = document.createElement('span');
    icon.className = 'toast-icon';
    icon.innerHTML = type === 'success' ? ICONS.check : type === 'error' ? ICONS.alert : ICONS.info;

    const content = document.createElement('div');
    content.className = 'toast-message';

    const titleEl = document.createElement('div');
    titleEl.className = 'toast-title';
    titleEl.textContent = message;
    content.appendChild(titleEl);

    let detailEl: HTMLPreElement | null = null;
    if (detail) {
      detailEl = document.createElement('pre');
      detailEl.className = 'toast-detail';
      detailEl.textContent = detail;
      content.appendChild(detailEl);
    }

    if (type === 'error' && this.canSendErrorToChat()) {
      const actionsRow = document.createElement('div');
      actionsRow.className = 'toast-actions';

      const sendAgentBtn = document.createElement('button');
      sendAgentBtn.type = 'button';
      sendAgentBtn.className = 'toast-send-agent-btn';
      sendAgentBtn.innerHTML = `${ICONS.sendUp}<span>Send to Agent</span>`;
      sendAgentBtn.setAttribute('aria-label', 'Send error to agent for diagnosis');
      sendAgentBtn.addEventListener('click', async () => {
        sendAgentBtn.disabled = true;
        sendAgentBtn.innerHTML = `${ICONS.spinner}<span>Sending...</span>`;
        try {
          await sendStudioErrorToChat({ errorTitle: message, errorDetail: detail || message });
          sendAgentBtn.innerHTML = `${ICONS.check}<span>Sent to Agent</span>`;
          sendAgentBtn.classList.add('sent');
        } catch (err: any) {
          sendAgentBtn.disabled = false;
          sendAgentBtn.innerHTML = `${ICONS.sendUp}<span>Retry Send</span>`;
          const errMsg = err?.message || String(err);
          console.error('[StudioNotifier] Failed to send error to agent:', {
            message,
            error: errMsg,
            raw: err,
          });
          this.emitErrorLog(`Send to Agent failed for "${message}"`, errMsg);
          if (!detailEl) {
            detailEl = document.createElement('pre');
            detailEl.className = 'toast-detail';
            content.insertBefore(detailEl, actionsRow);
          }
          detailEl.textContent = detail
            ? `${detail}\n\n[Send to Agent failed]\n${errMsg}`
            : `[Send to Agent failed]\n${errMsg}`;
        }
      });

      actionsRow.appendChild(sendAgentBtn);
      content.appendChild(actionsRow);
    }

    const closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'toast-close';
    closeBtn.innerHTML = ICONS.close;
    closeBtn.setAttribute('aria-label', 'Dismiss notification');
    closeBtn.onclick = () => toast.remove();

    toast.appendChild(icon);
    toast.appendChild(content);
    toast.appendChild(closeBtn);
    container.appendChild(toast);

    if (duration > 0) {
      setTimeout(() => {
        toast.classList.add('toast-fade-out');
        setTimeout(() => toast.remove(), 240);
      }, duration);
    }

    return () => {
      toast.remove();
    };
  }

  public static info(message: string, duration = 3000): () => void {
    return this.show(message, 'info', duration);
  }

  public static success(message: string, duration = 3800): void {
    this.show(message, 'success', duration);
  }

  public static error(message: string, detail?: string): void {
    console.error('[Game Studio Error]', {
      timestamp: new Date().toISOString(),
      message,
      detail: detail || '',
    });
    this.emitErrorLog(message, detail);
    this.show(message, 'error', 0, detail);
  }

  public static fatal(title: string, error: unknown, context?: string): void {
    console.error('[Game Studio FATAL]', title, error, context ?? '');
    const existing = document.getElementById('fatal-error-overlay');
    if (existing) {
      existing.remove();
    }

    const overlay = document.createElement('div');
    overlay.id = 'fatal-error-overlay';
    overlay.className = 'modal-overlay';
    overlay.setAttribute('role', 'alertdialog');
    overlay.setAttribute('aria-modal', 'true');

    const errorMessage =
      error instanceof Error ? `${error.name}: ${error.message}` : String(error);
    const errorStack = error instanceof Error && error.stack ? error.stack : '';

    const detailLines = [
      context ? `[Context] ${context}` : '',
      errorMessage,
      errorStack && errorStack !== errorMessage ? errorStack : '',
    ]
      .filter(Boolean)
      .join('\n\n');

    overlay.innerHTML = `
      <div class="fatal-dialog">
        <div class="fatal-icon-wrap">${ICONS.alert}</div>
        <h2 class="fatal-title"></h2>
        <p class="fatal-desc">A critical error occurred in Game Studio. Failed fast with diagnostics:</p>
        <pre class="fatal-pre"></pre>
        <div class="fatal-actions">
          ${this.canSendErrorToChat() ? `<button type="button" class="btn btn-sm btn-primary" id="fatal-send-agent-btn">${ICONS.sendUp}<span>Send to Agent</span></button>` : ''}
          <button type="button" class="btn btn-sm btn-danger" id="fatal-reconnect-btn">Reconnect &amp; Reset</button>
          <button type="button" class="btn btn-sm btn-outline" id="fatal-dismiss-btn">Dismiss (Esc)</button>
        </div>
      </div>
    `;

    const titleNode = overlay.querySelector('.fatal-title');
    if (titleNode) titleNode.textContent = title;
    const preNode = overlay.querySelector('.fatal-pre');
    if (preNode) preNode.textContent = detailLines;

    const cleanup = () => {
      window.removeEventListener('keydown', onEsc);
      overlay.remove();
    };
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        cleanup();
      }
    };
    window.addEventListener('keydown', onEsc);

    const fatalSendBtn = overlay.querySelector('#fatal-send-agent-btn') as HTMLButtonElement | null;
    fatalSendBtn?.addEventListener('click', async () => {
      if (!fatalSendBtn) return;
      fatalSendBtn.disabled = true;
      fatalSendBtn.innerHTML = `${ICONS.spinner}<span>Sending...</span>`;
      try {
        await sendStudioErrorToChat({ errorTitle: title, errorDetail: detailLines });
        fatalSendBtn.innerHTML = `${ICONS.check}<span>Sent to Agent</span>`;
      } catch (err) {
        fatalSendBtn.disabled = false;
        fatalSendBtn.innerHTML = `${ICONS.sendUp}<span>Retry Send</span>`;
        console.error('[StudioNotifier] Failed to send fatal error to agent:', err);
      }
    });

    const reconnectBtn = overlay.querySelector('#fatal-reconnect-btn') as HTMLButtonElement | null;
    reconnectBtn?.addEventListener('click', async () => {
      if (!reconnectBtn) return;
      if (!this.recoveryHandler) {
        cleanup();
        return;
      }
      reconnectBtn.disabled = true;
      reconnectBtn.textContent = 'Reconnecting...';
      try {
        await this.recoveryHandler();
        cleanup();
      } catch (err) {
        reconnectBtn.disabled = false;
        reconnectBtn.textContent = 'Retry Reconnect';
        const errText = err instanceof Error ? err.message : String(err);
        if (preNode) {
          preNode.textContent = `${detailLines}\n\n[Reconnect failed]\n${errText}`;
        }
        console.error('[StudioNotifier] Recovery reconnect failed:', err);
      }
    });
    overlay.querySelector('#fatal-dismiss-btn')?.addEventListener('click', cleanup);

    document.body.appendChild(overlay);
  }
}

class FloatingTooltipController {
  private readonly tipEl: HTMLElement;
  private activeTarget: HTMLElement | null = null;

  constructor() {
    let existing = document.getElementById('floating-tip');
    if (!existing) {
      existing = document.createElement('div');
      existing.id = 'floating-tip';
      existing.setAttribute('role', 'tooltip');
      existing.setAttribute('aria-hidden', 'true');
      document.body.appendChild(existing);
    }
    this.tipEl = existing;
    this.bindGlobalListeners();
  }

  private bindGlobalListeners(): void {
    const hoverCapable = () =>
      typeof window.matchMedia === 'function' && window.matchMedia('(hover: hover)').matches;

    document.addEventListener(
      'pointerenter',
      (e) => {
        if (!hoverCapable()) return;
        const target = (e.target as HTMLElement | null)?.closest?.('[data-tip]') as HTMLElement | null;
        if (target) {
          this.show(target);
        }
      },
      true
    );

    document.addEventListener(
      'pointerleave',
      (e) => {
        const target = (e.target as HTMLElement | null)?.closest?.('[data-tip]') as HTMLElement | null;
        if (target && target === this.activeTarget) {
          this.hide();
        }
      },
      true
    );

    document.addEventListener(
      'pointerdown',
      () => {
        this.hide();
      },
      true
    );

    document.addEventListener(
      'focusin',
      (e) => {
        const target = (e.target as HTMLElement | null)?.closest?.('[data-tip]') as HTMLElement | null;
        if (target && target.matches(':focus-visible')) {
          this.show(target);
        }
      },
      true
    );

    document.addEventListener(
      'focusout',
      () => {
        this.hide();
      },
      true
    );

    window.addEventListener('scroll', () => this.hide(), true);
    window.addEventListener('resize', () => this.hide());
    window.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') this.hide();
    });
  }

  public show(target: HTMLElement): void {
    const text = target.getAttribute('data-tip');
    if (!text) {
      this.hide();
      return;
    }
    const kbd = target.getAttribute('data-kbd');
    const axis = target.getAttribute('data-axis') || 'bottom';

    this.activeTarget = target;
    this.tipEl.innerHTML = kbd
      ? `<span>${escapeHtmlStatic(text)}</span><kbd>${escapeHtmlStatic(kbd)}</kbd>`
      : `<span>${escapeHtmlStatic(text)}</span>`;
    this.tipEl.setAttribute('aria-hidden', 'false');
    this.tipEl.classList.add('visible');

    const rect = target.getBoundingClientRect();
    const tipRect = this.tipEl.getBoundingClientRect();
    const gap = 7;
    const pad = 8;

    let left = rect.left + rect.width / 2 - tipRect.width / 2;
    let top =
      axis === 'top'
        ? rect.top - tipRect.height - gap
        : rect.bottom + gap;

    if (axis === 'top' && top < pad) {
      top = rect.bottom + gap;
    } else if (axis !== 'top' && top + tipRect.height > window.innerHeight - pad) {
      top = rect.top - tipRect.height - gap;
    }

    left = Math.max(pad, Math.min(window.innerWidth - tipRect.width - pad, left));
    top = Math.max(pad, Math.min(window.innerHeight - tipRect.height - pad, top));

    this.tipEl.style.left = `${Math.round(left)}px`;
    this.tipEl.style.top = `${Math.round(top)}px`;
  }

  public hide(): void {
    this.activeTarget = null;
    this.tipEl.classList.remove('visible');
    this.tipEl.setAttribute('aria-hidden', 'true');
  }
}

export class PlaytestStudioUI {
  private headerEl: HTMLElement;
  private annotationBarEl: HTMLElement;
  private viewportEl: HTMLElement;
  private bugBarEl: HTMLElement;
  private readonly tooltipCtrl: FloatingTooltipController;

  public readonly annotator: BugAnnotator;
  public readonly runner: WasmRunner;
  private readonly h264Scrubber = new H264FrameScrubber();

  private activePkg = '.';
  private discoveredPackages: string[] = ['.'];
  private activeDvrIndex = 0;
  private dvrDurationSec = 30;
  private pauseSyncPromise: Promise<void> | null = null;
  private keypadVisible = false;
  private logsDrawerVisible = false;
  private isBuilding = false;
  private isDockBusy = false;
  private lastBuildFailure: BuildWasmFailure | null = null;
  private hostCaps: PlaytestHostCapabilities = getHostCapabilities();
  private envStatus: EnvStatus | undefined;
  private mcpConfig: MCPConfigView | undefined;

  // Zone 4 Agent Dock state
  private captureMode: 'frame' | 'clip' = 'frame';
  private includeLogs = true;
  private attachedSummary: string | null = null;

  private runnerMountEl!: HTMLElement;
  private annotationStageEl!: HTMLElement;
  private readyStateEl!: HTMLElement;
  private errorStateEl!: HTMLElement;
  private gameStageEl!: HTMLElement;
  private focusPillEl!: HTMLElement;
  private keypadOverlayEl!: HTMLElement;
  private logsDrawerEl!: HTMLElement;

  constructor(containers: {
    headerEl: HTMLElement;
    annotationBarEl: HTMLElement;
    viewportEl: HTMLElement;
    bugBarEl: HTMLElement;
  }) {
    this.headerEl = containers.headerEl;
    this.annotationBarEl = containers.annotationBarEl;
    this.viewportEl = containers.viewportEl;
    this.bugBarEl = containers.bugBarEl;
    this.tooltipCtrl = new FloatingTooltipController();

    this.renderHeader();
    this.renderAnnotationBar();
    this.renderViewport();
    this.renderAgentDock();

    const baseCanvas = this.viewportEl.querySelector(
      '#annotation-base-canvas'
    ) as HTMLCanvasElement;
    const overlayCanvas = this.viewportEl.querySelector(
      '#annotation-overlay-canvas'
    ) as HTMLCanvasElement;

    this.annotator = new BugAnnotator({
      baseCanvas,
      overlayCanvas,
      width: 640,
      height: 360,
      onHistoryChange: () => this.updateAnnotationControlsUI(),
    });

    this.runner = new WasmRunner(this.runnerMountEl, {
      onFrameRecorded: () => {
        const total = this.getDvrTotalFrames();
        this.activeDvrIndex = Math.max(0, total - 1);
        this.updateDvrScrubberUI();
        if (this.runner.isPaused() && this.annotator.getShapes().length === 0) {
          const liveCanvas = this.runner.getFrozenCanvas();
          if (liveCanvas && liveCanvas.width > 0 && liveCanvas.height > 0) {
            this.annotator.loadBaseFromCanvas(liveCanvas);
          }
        }
      },
      onPauseChange: (paused) => {
        this.handlePauseStateChanged(paused);
      },
      onFocusChange: (focused) => {
        this.updateFocusPillUI(focused);
      },
      onLog: (_level, _line, allLogs) => {
        this.updateLogsUI(allLogs);
      },
      onPanic: (message, allLogs) => {
        this.updateLogsUI(allLogs);
        this.showRuntimePanicView(message);
      },
    });
    StudioNotifier.setErrorLogSink((line) => this.runner.appendLog('error', line));

    this.bindEvents();
    this.setHostCapabilities(this.hostCaps);
    this.syncDockUI();
  }

  public setHostCapabilities(caps: PlaytestHostCapabilities): void {
    this.hostCaps = caps;
    this.updateChatCapabilitiesUI();
  }

  private hasActionableContext(): boolean {
    return this.runner.isRunning() || this.lastBuildFailure !== null;
  }

  private isBuildErrorMode(): boolean {
    return this.lastBuildFailure !== null && !this.runner.isRunning();
  }

  private updateChatCapabilitiesUI(): void {
    const { canFullscreen, displayMode } = this.hostCaps;

    const fullscreenBtn = this.headerEl.querySelector(
      '#btn-fullscreen-toggle'
    ) as HTMLButtonElement | null;
    if (fullscreenBtn) {
      const isFs = displayMode === 'fullscreen';
      fullscreenBtn.classList.toggle('hidden', !canFullscreen);
      fullscreenBtn.disabled = !canFullscreen;
      fullscreenBtn.innerHTML = isFs ? ICONS.exitFullscreen : ICONS.fullscreen;
      const tip = isFs ? 'Exit Fullscreen' : 'Fullscreen Playtest';
      fullscreenBtn.setAttribute('data-tip', tip);
      fullscreenBtn.setAttribute('aria-label', tip);
      fullscreenBtn.setAttribute('aria-pressed', String(isFs));
    }

    const sendBuildErrBtn = this.viewportEl.querySelector(
      '#btn-send-build-error'
    ) as HTMLButtonElement | null;
    if (sendBuildErrBtn) {
      sendBuildErrBtn.classList.toggle('hidden', !this.hostCaps.canMessage);
      sendBuildErrBtn.disabled = !this.hostCaps.canMessage;
    }

    this.syncDockUI();
  }

  private syncDockUI(): void {
    const { canMessage, canUpdateModelContext, canDownloadFile } = this.hostCaps;
    const hasAnyDockCap = canMessage || canUpdateModelContext || canDownloadFile;
    this.bugBarEl.classList.toggle('hidden', !hasAnyDockCap);

    const actionable = this.hasActionableContext();
    const buildErrMode = this.isBuildErrorMode();
    const canCaptureGame = this.runner.isRunning();

    // (a) Conditional 24px Attached-State Banner
    const attachedBanner = this.bugBarEl.querySelector('#dock-attached-banner') as HTMLElement | null;
    const attachedLabel = this.bugBarEl.querySelector('#dock-attached-label') as HTMLElement | null;
    if (attachedBanner && attachedLabel) {
      const showAttached = Boolean(this.attachedSummary && canUpdateModelContext);
      attachedBanner.classList.toggle('hidden', !showAttached);
      attachedLabel.textContent = this.attachedSummary
        ? `Attached to next chat message · ${this.attachedSummary}`
        : 'Attached to next chat message';
    }

    // (b) M3 Input Chip Context Tray
    const buildErrChip = this.bugBarEl.querySelector('#chip-build-error') as HTMLButtonElement | null;
    const frameChip = this.bugBarEl.querySelector('#chip-frame') as HTMLButtonElement | null;
    const clipGroup = this.bugBarEl.querySelector('#chip-clip-group') as HTMLElement | null;
    const clipChip = this.bugBarEl.querySelector('#chip-clip') as HTMLButtonElement | null;
    const dvrSelect = this.bugBarEl.querySelector('#dvr-duration-select') as HTMLSelectElement | null;
    const logsChip = this.bugBarEl.querySelector('#chip-logs') as HTMLButtonElement | null;
    const downloadBtn = this.bugBarEl.querySelector('#btn-dock-download') as HTMLButtonElement | null;

    if (buildErrChip) {
      buildErrChip.classList.toggle('hidden', !buildErrMode);
      buildErrChip.setAttribute('aria-pressed', String(buildErrMode));
      buildErrChip.disabled = this.isDockBusy;
    }

    if (frameChip) {
      const frameActive = canCaptureGame && this.captureMode === 'frame';
      frameChip.setAttribute('aria-pressed', String(frameActive));
      frameChip.disabled = !canCaptureGame || this.isDockBusy;
    }

    if (clipChip && clipGroup) {
      const clipActive = canCaptureGame && this.captureMode === 'clip';
      clipChip.setAttribute('aria-pressed', String(clipActive));
      clipChip.disabled = !canCaptureGame || this.isDockBusy;
      clipGroup.classList.toggle('active', clipActive);
    }

    if (dvrSelect) {
      dvrSelect.disabled = !canCaptureGame || this.isDockBusy;
      const targetVal = String(this.dvrDurationSec);
      if (dvrSelect.value !== targetVal) {
        const hasOpt = Array.from(dvrSelect.options).some((opt) => opt.value === targetVal);
        if (!hasOpt) {
          const opt = document.createElement('option');
          opt.value = targetVal;
          opt.textContent = `${this.dvrDurationSec}s`;
          dvrSelect.appendChild(opt);
        }
        dvrSelect.value = targetVal;
      }
    }

    if (logsChip) {
      logsChip.setAttribute('aria-pressed', String(canCaptureGame && this.includeLogs));
      logsChip.disabled = !canCaptureGame || this.isDockBusy;
    }

    if (downloadBtn) {
      downloadBtn.classList.toggle('hidden', !canDownloadFile);
      downloadBtn.disabled = !canDownloadFile || !canCaptureGame || this.isDockBusy;
      const dlTip =
        this.captureMode === 'clip'
          ? `Save ${this.dvrDurationSec}s DVR Clip (.mp4)`
          : 'Save Annotated Frame (.png)';
      downloadBtn.setAttribute('data-tip', dlTip);
      downloadBtn.setAttribute('aria-label', dlTip);
    }

    // (c) Composer + Strictly 2 Action Buttons (Attach & Send)
    const composer = this.bugBarEl.querySelector('#bug-note-input') as HTMLTextAreaElement | null;
    const attachBtn = this.bugBarEl.querySelector('#btn-dock-attach') as HTMLButtonElement | null;
    const sendBtn = this.bugBarEl.querySelector('#btn-dock-send') as HTMLButtonElement | null;

    if (composer) {
      composer.placeholder = buildErrMode
        ? 'Add context about this build error...'
        : canCaptureGame
          ? 'Describe bug or note...'
          : 'Run a game to capture frames, clips, or logs...';
    }

    if (attachBtn) {
      attachBtn.classList.toggle('hidden', !canUpdateModelContext);
      attachBtn.disabled = !canUpdateModelContext || !actionable || this.isDockBusy;
      const attachTip = buildErrMode
        ? 'Attach Build Error to next chat message'
        : this.captureMode === 'clip'
          ? `Attach ${this.dvrDurationSec}s DVR Clip to next chat message`
          : 'Attach Annotated Frame to next chat message';
      attachBtn.setAttribute('data-tip', attachTip);
      attachBtn.setAttribute('aria-label', `${attachTip} (Shift+Cmd+Enter)`);
    }

    if (sendBtn) {
      sendBtn.classList.toggle('hidden', !canMessage);
      sendBtn.disabled = !canMessage || !actionable || this.isDockBusy;
      const sendTip = buildErrMode
        ? 'Send Build Error to chat now'
        : this.captureMode === 'clip'
          ? `Send ${this.dvrDurationSec}s DVR Clip to chat`
          : 'Send Annotated Frame to chat';
      sendBtn.setAttribute('data-tip', sendTip);
      sendBtn.setAttribute('aria-label', `${sendTip} (Cmd+Enter)`);
    }
  }

  public applyOpenPlaytestPayload(payload: OpenPlaytestPayload): void {
    if (typeof payload.runnerOrigin === 'string' && payload.runnerOrigin.trim()) {
      this.runner.setTrustedRunnerOrigin(payload.runnerOrigin);
    }
    if (typeof payload.workspace === 'string') {
      setWorkspacePath(payload.workspace);
    }
    if (Array.isArray(payload.packages) && payload.packages.length > 0) {
      this.discoveredPackages = [...payload.packages];
    }
    if (typeof payload.pkg === 'string' && payload.pkg.trim()) {
      this.activePkg = payload.pkg.trim();
    } else if (!this.activePkg) {
      this.activePkg = '.';
    }
    if (typeof payload.muted === 'boolean') {
      this.applyMutedState(payload.muted);
    }
    if (typeof payload.dvrDurationSec === 'number' && payload.dvrDurationSec > 0) {
      this.setDvrDurationSec(payload.dvrDurationSec, false);
    }
    if (payload.theme) {
      setThemePreference(normalizeThemePreference(payload.theme));
    }
    this.updateHeaderInputsUI();

    if (payload.autoBuild && getWorkspacePath().trim() && !this.isBuilding) {
      void this.handleBuildAndRun();
    }
  }

  public applyPlaytestState(state: PlaytestStatePayload): void {
    if (typeof state.captureUploadUrl === 'string' && typeof state.uploadToken === 'string') {
      setCaptureUploadConfig(state.captureUploadUrl, state.uploadToken);
    }
    if (typeof state.runnerOrigin === 'string' && state.runnerOrigin.trim()) {
      this.runner.setTrustedRunnerOrigin(state.runnerOrigin);
    }
    if (state.envStatus) {
      this.envStatus = state.envStatus;
    }
    if (state.mcpConfig) {
      this.mcpConfig = state.mcpConfig;
    }
    if (Array.isArray(state.packages) && state.packages.length > 0) {
      this.discoveredPackages = [...state.packages];
    }
    if (!getWorkspacePath().trim() && typeof state.workspace === 'string' && state.workspace.trim()) {
      setWorkspacePath(state.workspace);
      if (typeof state.pkg === 'string' && state.pkg.trim()) {
        this.activePkg = state.pkg.trim();
      }
    }
    if (typeof state.muted === 'boolean') {
      this.applyMutedState(state.muted);
    }
    if (typeof state.dvrDurationSec === 'number' && state.dvrDurationSec > 0) {
      this.setDvrDurationSec(state.dvrDurationSec, false);
    }
    if (state.theme) {
      setThemePreference(normalizeThemePreference(state.theme));
    }
    this.updateHeaderInputsUI();
  }

  private applyMutedState(muted: boolean): void {
    this.runner.setMuted(muted);
    const muteBtn = this.headerEl.querySelector('#btn-mute-toggle') as HTMLButtonElement | null;
    if (muteBtn) {
      muteBtn.innerHTML = muted ? ICONS.volumeOff : ICONS.volume;
      muteBtn.setAttribute('aria-pressed', String(muted));
      const tip = muted ? 'Unmute Game Audio' : 'Mute Game Audio';
      muteBtn.setAttribute('data-tip', tip);
      muteBtn.setAttribute('aria-label', tip);
    }
  }

  public resetStudioState(): void {
    this.isBuilding = false;
    this.isDockBusy = false;
    this.pauseSyncPromise = null;
    this.activeDvrIndex = 0;
    this.attachedSummary = null;
    this.h264Scrubber.cancel();
    clearCaptureUploadConfig();
    this.annotator.resetHistory();
    this.showReadyStateView();
    this.setBuildButtonsLoading(false);
    this.updateDvrScrubberUI();
    this.updateChatCapabilitiesUI();
  }

  public teardown(): void {
    this.isBuilding = false;
    this.isDockBusy = false;
    this.pauseSyncPromise = null;
    this.h264Scrubber.cancel();
    this.runner.destroy();
    clearCaptureUploadConfig();
  }

  /**
   * Compact project pill text: shows only <dir> when pkg is `.`, or `<dir> (<pkg>)` when distinct.
   */
  private formatProjectBadgeLabel(workspacePath: string, pkg: string): string {
    const trimmed = (workspacePath || '').trim().replace(/\/+$/, '');
    if (!trimmed) {
      return 'Open Project';
    }
    const parts = trimmed.split('/').filter(Boolean);
    const baseName = parts[parts.length - 1] || trimmed;
    const cleanPkg = (pkg || '.').trim() || '.';
    return cleanPkg === '.' ? baseName : `${baseName} (${cleanPkg})`;
  }

  private openProjectPicker(): void {
    this.tooltipCtrl.hide();
    openStudioProjectModal({
      currentWorkspace: getWorkspacePath(),
      currentPkg: this.activePkg,
      onSelectProject: (workspacePath: string, pkg: string) => {
        setWorkspacePath(workspacePath);
        this.activePkg = (pkg || '.').trim() || '.';
        if (!this.discoveredPackages.includes(this.activePkg)) {
          this.discoveredPackages = [this.activePkg];
        }
        this.updateHeaderInputsUI();
        void savePreferences({ workspace: workspacePath, pkg: this.activePkg }).catch((err) => {
          console.warn('[PlaytestStudioUI] Failed to persist project selection:', err);
        });
        StudioNotifier.info(
          `Selected project: ${this.formatProjectBadgeLabel(workspacePath, this.activePkg)}`,
          2400
        );
      },
    });
  }

  private openSettings(): void {
    this.tooltipCtrl.hide();
    openStudioSettingsDialog({
      workspace: getWorkspacePath(),
      pkg: this.activePkg,
      packages: this.discoveredPackages,
      dvrDurationSec: this.dvrDurationSec,
      muted: this.runner.isMuted(),
      theme: getThemePreference(),
      envStatus: this.envStatus,
      mcpConfig: this.mcpConfig,
      refreshState: async () => {
        if (!this.hostCaps.canCallServerTools) {
          return {
            envStatus: this.envStatus,
            mcpConfig: this.mcpConfig,
          };
        }
        const fresh = await fetchPlaytestSessionState();
        this.applyPlaytestState(fresh);
        return fresh;
      },
      onPkgChange: async (nextPkg: string) => {
        this.activePkg = (nextPkg || '.').trim() || '.';
        this.updateHeaderInputsUI();
        await savePreferences({ pkg: this.activePkg });
      },
      onDvrDurationChange: async (sec: number) => {
        this.setDvrDurationSec(sec, false);
        await savePreferences({ dvrDurationSec: this.dvrDurationSec });
      },
      onMutedChange: async (muted: boolean) => {
        this.applyMutedState(muted);
        await savePreferences({ muted });
      },
      onThemeChange: async (theme: StudioThemePreference) => {
        setThemePreference(theme);
        await savePreferences({ theme });
      },
      onReloadMcpServer: async (update?: MCPConfigUpdate) => {
        if (!this.hostCaps.canCallServerTools) {
          throw new Error('Not connected to the Game Studio MCP server.');
        }
        const fresh = await reloadMcpServer(update);
        this.applyPlaytestState(fresh);
        return fresh;
      },
    });
  }

  private renderHeader(): void {
    const ws = getWorkspacePath();
    const badgeLabel = this.formatProjectBadgeLabel(ws, this.activePkg);
    const badgeTip = ws
      ? `${ws} (${this.activePkg || '.'})`
      : 'Open a Go Ebitengine project';

    this.headerEl.innerHTML = `
      <div class="zone-top-left">
        <button
          type="button"
          id="btn-home-ready"
          class="brand-home-btn"
          data-tip="Return to Ready Card"
          data-axis="bottom"
          aria-label="Game Studio Home"
        >
          ${renderBrandLogoSvg(20, 'hdr')}
          <span class="brand-wordmark hide-narrow">Game Studio</span>
        </button>

        <button
          type="button"
          id="playtest-project-label"
          class="project-pill"
          data-tip="${this.escapeAttr(badgeTip)}"
          data-axis="bottom"
          aria-label="Open Go project and package"
        >
          <span id="playtest-project-text" class="project-pill-text">${this.escapeHtml(badgeLabel)}</span>
        </button>
      </div>

      <div class="zone-top-right" role="toolbar" focusgroup="toolbar wrap" aria-label="Playtest controls">
        <div class="palette-group" role="group" aria-label="Playback and overlays">
          <button
            type="button"
            id="btn-build-run"
            class="icon-btn icon-btn-primary"
            data-tip="Compile &amp; Run Go WASM"
            data-axis="bottom"
            aria-label="Compile and Run Go WASM"
          >
            ${ICONS.play}
          </button>

          <button
            type="button"
            id="btn-pause-toggle"
            class="icon-btn icon-btn-warning"
            disabled
            aria-pressed="false"
            data-tip="Pause &amp; Open DVR"
            data-kbd="F8"
            data-axis="bottom"
            aria-label="Pause and Open DVR (F8)"
          >
            ${ICONS.pause}
          </button>

          <button
            type="button"
            id="btn-mute-toggle"
            class="icon-btn"
            aria-pressed="false"
            data-tip="Mute Game Audio"
            data-axis="bottom"
            aria-label="Mute Game Audio"
          >
            ${ICONS.volume}
          </button>

          <button
            type="button"
            id="btn-logs-toggle"
            class="icon-btn icon-btn-badge"
            aria-pressed="false"
            data-tip="WASM Console Logs"
            data-axis="bottom"
            aria-label="Toggle WASM Console Logs"
          >
            ${ICONS.terminal}
            <span id="logs-count-badge" class="badge-count">0</span>
          </button>

          <button
            type="button"
            id="btn-keypad-toggle"
            class="icon-btn"
            aria-pressed="false"
            data-tip="Virtual Gamepad"
            data-axis="bottom"
            aria-label="Toggle On-Screen Virtual Gamepad"
          >
            ${ICONS.gamepad}
          </button>

          <button
            type="button"
            id="btn-fullscreen-toggle"
            class="icon-btn hidden"
            aria-pressed="false"
            data-tip="Fullscreen Playtest"
            data-axis="bottom"
            aria-label="Toggle Fullscreen Playtest"
          >
            ${ICONS.fullscreen}
          </button>
        </div>

        <button
          type="button"
          id="btn-open-settings"
          class="icon-btn"
          data-tip="Settings"
          data-kbd="⌘,"
          data-axis="bottom"
          aria-label="Settings (Cmd+,)"
        >
          ${ICONS.settings}
        </button>
      </div>
    `;
  }

  private renderAnnotationBar(): void {
    const swatchesHtml = QA_COLOR_SWATCHES.map(
      (s, idx) => `
        <button
          type="button"
          class="qa-color-swatch"
          data-color="${s.hex}"
          style="background-color: ${s.hex};"
          aria-pressed="${String(idx === 0)}"
          data-tip="${this.escapeAttr(s.name)}"
          data-axis="bottom"
          aria-label="Annotation color ${this.escapeAttr(s.name)}"
        ></button>
      `
    ).join('');

    this.annotationBarEl.innerHTML = `
      <div class="strip-cluster" role="toolbar" focusgroup="toolbar wrap" aria-label="DVR annotation tools">
        <div class="palette-group" role="group" aria-label="Annotation tools">
          <button
            type="button"
            class="icon-btn ann-tool-btn"
            data-tool="box"
            aria-pressed="true"
            data-tip="Bounding Box"
            data-kbd="B"
            data-axis="bottom"
            aria-label="Bounding Box Tool (B)"
          >${ICONS.box}</button>
          <button
            type="button"
            class="icon-btn ann-tool-btn"
            data-tool="arrow"
            aria-pressed="false"
            data-tip="Pointer Arrow"
            data-kbd="A"
            data-axis="bottom"
            aria-label="Pointer Arrow Tool (A)"
          >${ICONS.arrow}</button>
          <button
            type="button"
            class="icon-btn ann-tool-btn"
            data-tool="pen"
            aria-pressed="false"
            data-tip="Freehand Pen"
            data-kbd="P"
            data-axis="bottom"
            aria-label="Freehand Pen Tool (P)"
          >${ICONS.pen}</button>
          <button
            type="button"
            class="icon-btn ann-tool-btn"
            data-tool="text"
            aria-pressed="false"
            data-tip="Callout Note"
            data-kbd="T"
            data-axis="bottom"
            aria-label="Callout Note Tool (T)"
          >${ICONS.text}</button>
        </div>

        <div class="qa-swatch-group" role="group" aria-label="Annotation colors">
          ${swatchesHtml}
        </div>

        <div class="strip-divider"></div>

        <div class="palette-group" role="group" aria-label="Annotation history">
          <button
            type="button"
            id="btn-ann-undo"
            class="icon-btn"
            disabled
            data-tip="Undo"
            data-kbd="⌘Z"
            data-axis="bottom"
            aria-label="Undo Annotation (Cmd+Z)"
          >${ICONS.undo}</button>
          <button
            type="button"
            id="btn-ann-redo"
            class="icon-btn"
            disabled
            data-tip="Redo"
            data-kbd="⇧⌘Z"
            data-axis="bottom"
            aria-label="Redo Annotation (Shift+Cmd+Z)"
          >${ICONS.redo}</button>
          <button
            type="button"
            id="btn-ann-clear"
            class="icon-btn"
            disabled
            data-tip="Clear Annotations"
            data-axis="bottom"
            aria-label="Clear All Annotations"
          >${ICONS.clear}</button>
        </div>
      </div>

      <div class="strip-cluster" role="region" aria-label="2-Minute DVR Frame Scrubber">
        <button
          type="button"
          id="btn-dvr-prev"
          class="icon-btn"
          disabled
          data-tip="Previous Frame"
          data-kbd="←"
          data-axis="bottom"
          aria-label="Step Back 1 Frame (Left Arrow)"
        >${ICONS.stepBack}</button>
        <input
          type="range"
          id="dvr-scrubber-slider"
          class="dvr-slider"
          min="0"
          max="0"
          step="1"
          value="0"
          disabled
          aria-label="Scrub recorded gameplay frames"
        />
        <button
          type="button"
          id="btn-dvr-next"
          class="icon-btn"
          disabled
          data-tip="Next Frame"
          data-kbd="→"
          data-axis="bottom"
          aria-label="Step Forward 1 Frame (Right Arrow)"
        >${ICONS.stepFwd}</button>
        <span
          id="dvr-frame-badge"
          class="dvr-frame-badge"
          data-tip="Live (0.0s)"
          data-axis="bottom"
        >0.0s</span>
      </div>
    `;
  }

  private renderViewport(): void {
    const ws = getWorkspacePath();
    this.viewportEl.innerHTML = `
      <!-- 1. Ready State (before first WASM build) -->
      <div id="viewport-ready-state" class="viewport-state-panel">
        <div class="ready-card">
          <div class="ready-header">
            <div class="ready-logo-chip">${renderBrandLogoSvg(22, 'ready')}</div>
            <h2 class="ready-title">Ebitengine Live Playtest</h2>
          </div>
          <p class="ready-subtitle">
            Compile and run your Go Ebitengine game at 60 FPS. Press <kbd>F8</kbd> or <kbd>\`</kbd> to pause, scrub DVR, and annotate frames.
          </p>

          <div class="ready-field">
            <label for="ready-workspace-input" class="ready-field-label">Go Project Directory</label>
            <div class="ready-input-row">
              <input
                type="text"
                id="ready-workspace-input"
                class="input-text"
                placeholder="/path/to/ebitengine-game"
                value="${this.escapeAttr(ws)}"
                spellcheck="false"
              />
              <button
                type="button"
                id="btn-ready-open-project"
                class="btn btn-sm btn-outline"
                aria-label="Browse Go project and package"
              >
                ${ICONS.folder}<span>Browse</span>
              </button>
            </div>
          </div>

          <div class="ready-actions">
            <button type="button" id="btn-ready-build" class="btn btn-primary btn-lg">
              ${ICONS.play}<span>Run Game</span>
            </button>
          </div>
        </div>
      </div>

      <!-- 2. Build Error / Runtime Panic State (HTTP 422 fail-fast view) -->
      <div id="viewport-error-state" class="viewport-state-panel hidden">
        <div class="error-card">
          <div class="error-card-header">
            <div class="error-title-wrap">
              <span class="error-icon-wrap">${ICONS.alert}</span>
              <div>
                <h3 id="error-state-title" class="error-card-title">Go WASM Compilation Failed</h3>
                <div id="error-state-meta" class="error-card-meta"></div>
              </div>
            </div>
            <div class="error-card-actions">
              <button type="button" id="btn-retry-build" class="btn btn-sm btn-outline">
                ${ICONS.rebuild}<span>Retry Build</span>
              </button>
              <button type="button" id="btn-send-build-error" class="btn btn-sm btn-danger">
                ${ICONS.sendUp}<span>Send Error</span>
              </button>
            </div>
          </div>
          <pre id="error-state-traceback" class="error-traceback-pre"></pre>
        </div>
      </div>

      <!-- 3. Active Game + Frozen DVR Annotation Stage -->
      <div id="viewport-game-stage" class="viewport-game-stage hidden">
        <div id="wasm-runner-mount" class="wasm-runner-mount"></div>

        <div id="annotation-stage" class="annotation-stage hidden">
          <div class="annotation-canvas-wrapper">
            <canvas id="annotation-base-canvas" class="annotation-base-canvas"></canvas>
            <canvas id="annotation-overlay-canvas" class="annotation-overlay-canvas"></canvas>
          </div>
        </div>

        <!-- Focus & Controls Status Pill -->
        <button type="button" id="focus-status-pill" class="focus-status-pill unfocused">
          ${ICONS.gamepad}<span>Click to Focus Game</span>
        </button>

        <!-- Collapsible On-Screen Virtual Gamepad Overlay -->
        <div id="virtual-keypad-overlay" class="virtual-keypad-overlay hidden" aria-label="On-Screen Virtual Gamepad">
          <div class="keypad-dpad">
            <button type="button" class="keypad-btn dpad-up" data-code="ArrowUp" data-key="ArrowUp" aria-label="Up">${ICONS.chevronUp}</button>
            <div class="dpad-mid-row">
              <button type="button" class="keypad-btn dpad-left" data-code="ArrowLeft" data-key="ArrowLeft" aria-label="Left">${ICONS.chevronLeft}</button>
              <button type="button" class="keypad-btn dpad-down" data-code="ArrowDown" data-key="ArrowDown" aria-label="Down">${ICONS.chevronDown}</button>
              <button type="button" class="keypad-btn dpad-right" data-code="ArrowRight" data-key="ArrowRight" aria-label="Right">${ICONS.chevronRight}</button>
            </div>
          </div>
          <div class="keypad-actions">
            <button type="button" class="keypad-btn action-btn" data-code="KeyZ" data-key="z">Z</button>
            <button type="button" class="keypad-btn action-btn" data-code="KeyX" data-key="x">X</button>
            <button type="button" class="keypad-btn action-btn action-space" data-code="Space" data-key=" ">SPACE</button>
          </div>
        </div>

        <!-- Collapsible WASM Console & Stderr Drawer -->
        <div id="logs-drawer" class="logs-drawer hidden">
          <div class="logs-drawer-header">
            <span>WASM Console &amp; Runtime Logs (Last 200 lines)</span>
            <div class="logs-drawer-actions">
              <button type="button" id="btn-clear-logs" class="btn btn-sm btn-ghost">Clear</button>
              <button type="button" id="btn-close-logs" class="icon-btn" aria-label="Close logs drawer">${ICONS.close}</button>
            </div>
          </div>
          <pre id="logs-drawer-content" class="logs-drawer-pre">No WASM console output recorded yet.</pre>
        </div>
      </div>
    `;

    this.readyStateEl = this.viewportEl.querySelector('#viewport-ready-state') as HTMLElement;
    this.errorStateEl = this.viewportEl.querySelector('#viewport-error-state') as HTMLElement;
    this.gameStageEl = this.viewportEl.querySelector('#viewport-game-stage') as HTMLElement;
    this.runnerMountEl = this.viewportEl.querySelector('#wasm-runner-mount') as HTMLElement;
    this.annotationStageEl = this.viewportEl.querySelector('#annotation-stage') as HTMLElement;
    this.focusPillEl = this.viewportEl.querySelector('#focus-status-pill') as HTMLElement;
    this.keypadOverlayEl = this.viewportEl.querySelector('#virtual-keypad-overlay') as HTMLElement;
    this.logsDrawerEl = this.viewportEl.querySelector('#logs-drawer') as HTMLElement;
  }

  private renderAgentDock(): void {
    this.bugBarEl.innerHTML = `
      <!-- (a) Conditional 24px Attached-State Banner -->
      <div id="dock-attached-banner" class="attached-banner hidden">
        <span class="attached-banner-info">
          ${ICONS.attach}
          <span id="dock-attached-label">Attached to next chat message</span>
        </span>
        <button type="button" id="btn-clear-attached" class="attached-clear-btn">Clear</button>
      </div>

      <!-- (b) M3 Input Chip Context Tray + Save Local Copy -->
      <div class="dock-tray">
        <div class="dock-chips" role="group" aria-label="Context attachments">
          <button
            type="button"
            id="chip-build-error"
            class="m3-chip chip-danger hidden"
            aria-pressed="false"
          >
            ${ICONS.alert}<span>Build Error</span>
          </button>

          <button
            type="button"
            id="chip-frame"
            class="m3-chip"
            aria-pressed="true"
            data-tip="Include annotated PNG frame"
            data-axis="top"
          >
            ${ICONS.frameCap}<span>Frame</span>
          </button>

          <div id="chip-clip-group" class="chip-clip-group">
            <button
              type="button"
              id="chip-clip"
              class="m3-chip"
              aria-pressed="false"
              data-tip="Include 60 FPS H.264 DVR clip"
              data-axis="top"
            >
              ${ICONS.dvrClip}<span>Clip</span>
            </button>
            <select
              id="dvr-duration-select"
              class="chip-duration-select"
              aria-label="DVR clip export length"
            >
              <option value="10">10s</option>
              <option value="30" selected>30s</option>
              <option value="60">60s</option>
              <option value="120">120s</option>
            </select>
          </div>

          <button
            type="button"
            id="chip-logs"
            class="m3-chip"
            aria-pressed="true"
            data-tip="Include last 50 WASM console log lines"
            data-axis="top"
          >
            ${ICONS.terminal}<span id="chip-logs-label">Logs (0)</span>
          </button>
        </div>

        <button
          type="button"
          id="btn-dock-download"
          class="icon-btn hidden"
          data-tip="Save Annotated Frame (.png)"
          data-axis="top"
          aria-label="Save local copy"
        >
          ${ICONS.download}
        </button>
      </div>

      <!-- (c) Auto-Growing IME-Safe Composer + Strictly 2 Actions (Attach & Send) -->
      <div class="dock-composer-row">
        <textarea
          id="bug-note-input"
          class="dock-composer"
          rows="1"
          placeholder="Run a game to capture frames, clips, or logs..."
          aria-label="Message or bug note for agent"
        ></textarea>

        <div class="dock-actions">
          <button
            type="button"
            id="btn-dock-attach"
            class="btn btn-sm btn-tonal"
            data-tip="Attach to next chat message"
            data-kbd="⇧⌘↵"
            data-axis="top"
            aria-label="Attach to next chat message (Shift+Cmd+Enter)"
          >
            ${ICONS.attach}<span class="dock-btn-label">Attach</span>
          </button>

          <button
            type="button"
            id="btn-dock-send"
            class="btn btn-sm btn-primary"
            data-tip="Send to chat now"
            data-kbd="⌘↵"
            data-axis="top"
            aria-label="Send to chat now (Cmd+Enter)"
          >
            ${ICONS.sendUp}<span class="dock-btn-label">Send</span>
          </button>
        </div>
      </div>
    `;
  }

  private autoResizeComposer(el: HTMLTextAreaElement): void {
    el.style.height = 'auto';
    el.style.height = `${Math.min(76, Math.max(30, el.scrollHeight))}px`;
  }

  private bindEvents(): void {
    const readyWsInput = this.viewportEl.querySelector('#ready-workspace-input') as HTMLInputElement;

    const syncWs = (val: string) => {
      setWorkspacePath(val);
      if (readyWsInput && readyWsInput.value !== val) readyWsInput.value = val;
      this.updateHeaderInputsUI();
    };

    readyWsInput?.addEventListener('input', () => {
      syncWs(readyWsInput.value);
    });
    readyWsInput?.addEventListener('keydown', (e: KeyboardEvent) => {
      if (e.key === 'Enter' && !e.isComposing) {
        e.preventDefault();
        syncWs(readyWsInput.value);
        void this.handleBuildAndRun();
      }
    });

    this.headerEl.querySelector('#playtest-project-label')?.addEventListener('click', () => {
      this.openProjectPicker();
    });
    this.viewportEl.querySelector('#btn-ready-open-project')?.addEventListener('click', () => {
      this.openProjectPicker();
    });
    this.headerEl.querySelector('#btn-open-settings')?.addEventListener('click', () => {
      this.openSettings();
    });

    onWorkspaceChange(() => this.updateHeaderInputsUI());

    // Build & Run buttons
    this.headerEl.querySelector('#btn-build-run')?.addEventListener('click', () => {
      void this.handleBuildAndRun();
    });
    this.viewportEl.querySelector('#btn-ready-build')?.addEventListener('click', () => {
      if (readyWsInput) syncWs(readyWsInput.value);
      void this.handleBuildAndRun();
    });
    this.viewportEl.querySelector('#btn-retry-build')?.addEventListener('click', () => {
      void this.handleBuildAndRun();
    });

    // Quick Send Build Error button inside error card
    this.viewportEl.querySelector('#btn-send-build-error')?.addEventListener('click', () => {
      void this.handleSendBuildErrorToChat();
    });

    // Pause & Annotate toggle button
    this.headerEl.querySelector('#btn-pause-toggle')?.addEventListener('click', () => {
      this.runner.togglePause();
    });

    // Home button (return to Ready Card)
    this.headerEl.querySelector('#btn-home-ready')?.addEventListener('click', () => {
      this.showReadyStateView();
    });

    // Keypad toggle
    this.headerEl.querySelector('#btn-keypad-toggle')?.addEventListener('click', () => {
      this.keypadVisible = !this.keypadVisible;
      this.keypadOverlayEl.classList.toggle('hidden', !this.keypadVisible);
      this.headerEl
        .querySelector('#btn-keypad-toggle')
        ?.setAttribute('aria-pressed', String(this.keypadVisible));
    });

    // Mute toggle
    this.headerEl.querySelector('#btn-mute-toggle')?.addEventListener('click', () => {
      const muted = this.runner.toggleMuted();
      this.applyMutedState(muted);
      void savePreferences({ muted }).catch((err) => {
        console.warn('[PlaytestStudioUI] Failed to persist mute state:', err);
      });
    });

    // Logs drawer toggle
    this.headerEl.querySelector('#btn-logs-toggle')?.addEventListener('click', () => {
      this.logsDrawerVisible = !this.logsDrawerVisible;
      this.logsDrawerEl.classList.toggle('hidden', !this.logsDrawerVisible);
      this.headerEl
        .querySelector('#btn-logs-toggle')
        ?.setAttribute('aria-pressed', String(this.logsDrawerVisible));
    });
    this.headerEl.querySelector('#btn-fullscreen-toggle')?.addEventListener('click', () => {
      void this.handleToggleDisplayMode();
    });
    this.viewportEl.querySelector('#btn-close-logs')?.addEventListener('click', () => {
      this.logsDrawerVisible = false;
      this.logsDrawerEl.classList.add('hidden');
      this.headerEl.querySelector('#btn-logs-toggle')?.setAttribute('aria-pressed', 'false');
    });
    this.viewportEl.querySelector('#btn-clear-logs')?.addEventListener('click', () => {
      this.runner.clearConsoleLogs();
      this.updateLogsUI([]);
    });

    // Focus pill click focuses game
    this.focusPillEl.addEventListener('click', () => {
      if (!this.runner.isPaused()) {
        this.runner.focus();
      }
    });

    // Virtual Keypad buttons
    const keypadBtns = this.keypadOverlayEl.querySelectorAll('.keypad-btn');
    keypadBtns.forEach((btn) => {
      const el = btn as HTMLElement;
      const code = el.dataset.code || 'Space';
      const key = el.dataset.key || ' ';

      const press = (e: Event) => {
        e.preventDefault();
        el.classList.add('pressed');
        this.runner.dispatchVirtualKey(code, key, 'keydown');
      };
      const release = (e: Event) => {
        e.preventDefault();
        if (el.classList.contains('pressed')) {
          el.classList.remove('pressed');
          this.runner.dispatchVirtualKey(code, key, 'keyup');
        }
      };

      el.addEventListener('pointerdown', press);
      el.addEventListener('pointerup', release);
      el.addEventListener('pointerleave', release);
      el.addEventListener('pointercancel', release);
    });

    // Annotation Tool buttons
    const toolBtns = this.annotationBarEl.querySelectorAll('.ann-tool-btn');
    toolBtns.forEach((btn) => {
      btn.addEventListener('click', () => {
        const tool = (btn as HTMLElement).dataset.tool as AnnotationTool;
        if (tool) {
          this.selectAnnotationTool(tool);
        }
      });
    });

    // Annotation Color Swatches
    const swatches = this.annotationBarEl.querySelectorAll('.qa-color-swatch');
    swatches.forEach((sw) => {
      sw.addEventListener('click', () => {
        const hex = (sw as HTMLElement).dataset.color;
        if (hex) {
          this.annotator.setColor(hex);
          swatches.forEach((s) => s.setAttribute('aria-pressed', String(s === sw)));
        }
      });
    });

    // Annotation Undo / Redo / Clear
    this.annotationBarEl.querySelector('#btn-ann-undo')?.addEventListener('click', () => {
      this.annotator.undo();
    });
    this.annotationBarEl.querySelector('#btn-ann-redo')?.addEventListener('click', () => {
      this.annotator.redo();
    });
    this.annotationBarEl.querySelector('#btn-ann-clear')?.addEventListener('click', () => {
      this.annotator.clearAnnotations();
    });

    // DVR Frame Scrubber controls
    const dvrSlider = this.annotationBarEl.querySelector(
      '#dvr-scrubber-slider'
    ) as HTMLInputElement;
    dvrSlider.addEventListener('input', () => {
      const idx = Number.parseInt(dvrSlider.value, 10);
      void this.scrubToDvrFrame(idx);
    });

    this.annotationBarEl.querySelector('#btn-dvr-prev')?.addEventListener('click', () => {
      if (this.getDvrTotalFrames() > 0) {
        const nextIdx = Math.max(0, this.activeDvrIndex - 1);
        void this.scrubToDvrFrame(nextIdx);
      }
    });

    this.annotationBarEl.querySelector('#btn-dvr-next')?.addEventListener('click', () => {
      const total = this.getDvrTotalFrames();
      if (total > 0) {
        const nextIdx = Math.min(total - 1, this.activeDvrIndex + 1);
        void this.scrubToDvrFrame(nextIdx);
      }
    });

    // Zone 4: Attached banner Clear button
    this.bugBarEl.querySelector('#btn-clear-attached')?.addEventListener('click', () => {
      void this.handleClearAttachedContext();
    });

    // Zone 4: Context chips
    this.bugBarEl.querySelector('#chip-frame')?.addEventListener('click', () => {
      this.captureMode = 'frame';
      this.syncDockUI();
    });
    this.bugBarEl.querySelector('#chip-clip')?.addEventListener('click', () => {
      this.captureMode = 'clip';
      this.syncDockUI();
    });
    this.bugBarEl.querySelector('#chip-logs')?.addEventListener('click', () => {
      this.includeLogs = !this.includeLogs;
      this.syncDockUI();
    });

    const dvrDurationSelect = this.bugBarEl.querySelector(
      '#dvr-duration-select'
    ) as HTMLSelectElement | null;
    dvrDurationSelect?.addEventListener('change', () => {
      const parsed = Number.parseInt(dvrDurationSelect.value, 10);
      if (Number.isFinite(parsed)) {
        this.captureMode = 'clip';
        this.setDvrDurationSec(parsed, true);
      }
    });

    // Zone 4: Save Local Copy button
    this.bugBarEl.querySelector('#btn-dock-download')?.addEventListener('click', () => {
      if (this.captureMode === 'clip') {
        void this.handleDownloadVideo();
      } else {
        void this.handleDownloadFrame();
      }
    });

    // Zone 4: Auto-growing IME-safe composer + Attach / Send buttons
    const composer = this.bugBarEl.querySelector('#bug-note-input') as HTMLTextAreaElement;
    composer.addEventListener('input', () => this.autoResizeComposer(composer));
    composer.addEventListener('keydown', (e: KeyboardEvent) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key !== 'Enter') return;

      const hasMod = e.metaKey || e.ctrlKey;
      if (hasMod && e.shiftKey) {
        e.preventDefault();
        if (this.hostCaps.canUpdateModelContext && this.hasActionableContext()) {
          void this.handleDockAttach();
        }
        return;
      }

      if (hasMod || !e.shiftKey) {
        e.preventDefault();
        if (this.hostCaps.canMessage && this.hasActionableContext()) {
          void this.handleDockSend();
        }
      }
    });

    this.bugBarEl.querySelector('#btn-dock-attach')?.addEventListener('click', () => {
      void this.handleDockAttach();
    });
    this.bugBarEl.querySelector('#btn-dock-send')?.addEventListener('click', () => {
      void this.handleDockSend();
    });

    // Global capture-phase hotkeys: Cmd+, (Settings), F8/Backquote (Pause), and paused-mode annotation shortcuts
    window.addEventListener(
      'keydown',
      (e: KeyboardEvent) => {
        if ((e.metaKey || e.ctrlKey) && e.key === ',') {
          e.preventDefault();
          e.stopPropagation();
          this.openSettings();
          return;
        }

        const target = e.target as HTMLElement | null;
        const isInput =
          target &&
          (target.tagName === 'INPUT' ||
            target.tagName === 'TEXTAREA' ||
            target.tagName === 'SELECT' ||
            target.isContentEditable);

        if (e.code === 'F8' || (!isInput && e.code === 'Backquote')) {
          if (this.runner.isRunning()) {
            e.preventDefault();
            e.stopPropagation();
            this.runner.togglePause();
          }
          return;
        }

        if (isInput || !this.runner.isPaused()) {
          return;
        }

        if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'z') {
          e.preventDefault();
          if (e.shiftKey) {
            this.annotator.redo();
          } else {
            this.annotator.undo();
          }
          return;
        }

        if (e.code === 'KeyP') {
          e.preventDefault();
          this.selectAnnotationTool('pen');
        } else if (e.code === 'KeyA') {
          e.preventDefault();
          this.selectAnnotationTool('arrow');
        } else if (e.code === 'KeyB') {
          e.preventDefault();
          this.selectAnnotationTool('box');
        } else if (e.code === 'KeyT') {
          e.preventDefault();
          this.selectAnnotationTool('text');
        } else if (e.code === 'ArrowLeft') {
          e.preventDefault();
          void this.scrubToDvrFrame(Math.max(0, this.activeDvrIndex - 1));
        } else if (e.code === 'ArrowRight') {
          e.preventDefault();
          const total = this.getDvrTotalFrames();
          if (total > 0) {
            void this.scrubToDvrFrame(Math.min(total - 1, this.activeDvrIndex + 1));
          }
        }
      },
      { capture: true }
    );
  }

  private async handleClearAttachedContext(): Promise<void> {
    try {
      await clearAttachedChatContext();
      this.attachedSummary = null;
      this.syncDockUI();
      StudioNotifier.info('Cleared attached chat context.', 2200);
    } catch (err: any) {
      StudioNotifier.error('Failed to clear attached context', err?.message || String(err));
    }
  }

  private async handleDockSend(): Promise<void> {
    if (!this.hasActionableContext() || this.isDockBusy) return;
    if (this.isBuildErrorMode()) {
      await this.handleSendBuildErrorToChat();
      return;
    }
    if (this.captureMode === 'clip') {
      await this.handleSendVideoToChat();
    } else {
      await this.handleSendBugToChat();
    }
  }

  private async handleDockAttach(): Promise<void> {
    if (!this.hasActionableContext() || this.isDockBusy) return;
    if (this.isBuildErrorMode()) {
      await this.handleAttachBuildErrorToChat();
      return;
    }
    if (this.captureMode === 'clip') {
      await this.handleAttachVideoToChat();
    } else {
      await this.handleAttachBugToChat();
    }
  }

  private async handleToggleDisplayMode(): Promise<void> {
    if (!this.hostCaps.canFullscreen) {
      return;
    }
    const targetMode = this.hostCaps.displayMode === 'fullscreen' ? 'inline' : 'fullscreen';
    try {
      const actualMode = await requestPlaytestDisplayMode(targetMode);
      this.hostCaps = { ...this.hostCaps, displayMode: actualMode };
      this.updateChatCapabilitiesUI();
    } catch (err: any) {
      StudioNotifier.error('Failed to switch display mode', err?.message || String(err));
    }
  }

  public async handleBuildAndRun(): Promise<void> {
    if (this.isBuilding) {
      return;
    }

    const workspace = getWorkspacePath().trim();
    if (!workspace) {
      StudioNotifier.error(
        'Missing Go Workspace Path',
        'Click the project selector in the header bar to choose your Ebitengine Go project.'
      );
      this.openProjectPicker();
      return;
    }

    this.isBuilding = true;
    this.lastBuildFailure = null;
    this.setBuildButtonsLoading(true);
    this.syncDockUI();

    try {
      StudioNotifier.info(`Compiling Go WASM (${this.activePkg || '.'})...`, 2500);
      const headerBtn = this.headerEl.querySelector('#btn-build-run') as HTMLButtonElement | null;
      const result = await buildWasm({
        workspace,
        pkg: this.activePkg,
        onProgress: ({ progress, total }) => {
          if (headerBtn && typeof total === 'number' && total > 0 && progress > 0 && progress < total) {
            const pct = Math.min(99, Math.round((progress / total) * 100));
            headerBtn.setAttribute('data-tip', `Building WASM (${pct}%)`);
          }
        },
      });

      if (!result.ok) {
        this.lastBuildFailure = result;
        this.showBuildErrorView(result);
        StudioNotifier.error(
          'Go WASM Compilation Failed (HTTP 422)',
          result.compilerOutput.slice(0, 240)
        );
        return;
      }

      this.activePkg = result.pkg || '.';
      if (!this.discoveredPackages.includes(this.activePkg)) {
        this.discoveredPackages = [this.activePkg, ...this.discoveredPackages];
      }
      this.updateHeaderInputsUI();
      this.showActiveGameStage();
      this.h264Scrubber.cancel();
      this.annotator.resetHistory();
      await this.runner.launchBuild(result.buildId, result.runnerUrl);

      const pauseBtn = this.headerEl.querySelector('#btn-pause-toggle') as HTMLButtonElement | null;
      if (pauseBtn) {
        pauseBtn.disabled = false;
      }

      const mbSize = (result.wasmBytes / (1024 * 1024)).toFixed(2);
      StudioNotifier.success(
        `Built & launched ${result.pkg} (${mbSize} MB WASM in ${result.durationMs}ms)`
      );
      this.runner.focus();
    } catch (err: any) {
      StudioNotifier.error('WASM Build / Launch Error', err?.message || String(err));
    } finally {
      this.isBuilding = false;
      this.setBuildButtonsLoading(false);
      this.syncDockUI();
    }
  }

  private handlePauseStateChanged(paused: boolean): void {
    const pauseBtn = this.headerEl.querySelector('#btn-pause-toggle') as HTMLButtonElement | null;

    if (paused) {
      if (pauseBtn) {
        pauseBtn.innerHTML = ICONS.play;
        pauseBtn.setAttribute('aria-pressed', 'true');
        pauseBtn.setAttribute('data-tip', 'Resume Gameplay');
        pauseBtn.setAttribute('aria-label', 'Resume Gameplay (F8)');
      }

      this.annotationBarEl.classList.remove('hidden');
      this.annotationStageEl.classList.remove('hidden');

      void this.ensurePausedFrameLoaded(true);

      this.activeDvrIndex = Math.max(0, this.getDvrTotalFrames() - 1);
      this.updateDvrScrubberUI();
      this.updateFocusPillUI(false);
    } else {
      if (pauseBtn) {
        pauseBtn.innerHTML = ICONS.pause;
        pauseBtn.setAttribute('aria-pressed', 'false');
        pauseBtn.setAttribute('data-tip', 'Pause & Open DVR');
        pauseBtn.setAttribute('aria-label', 'Pause and Open DVR (F8)');
      }

      this.h264Scrubber.cancel();
      this.annotator.resetHistory();
      this.annotationBarEl.classList.add('hidden');
      this.annotationStageEl.classList.add('hidden');
      this.runner.focus();
    }
  }

  private getDvrTotalFrames(): number {
    const track = this.runner.getDvrVideoTrack();
    return track ? track.chunks.length : 0;
  }

  private getDvrRelativeSec(index: number): number | null {
    const track = this.runner.getDvrVideoTrack();
    if (!track || track.chunks.length === 0) {
      return null;
    }
    const clamped = Math.max(0, Math.min(track.chunks.length - 1, Math.floor(index)));
    const lastTsUs = track.chunks[track.chunks.length - 1].timestampUs;
    const curTsUs = track.chunks[clamped].timestampUs;
    const raw = (curTsUs - lastTsUs) / 1_000_000;
    return Math.abs(raw) < 0.005 ? 0 : Number(raw.toFixed(2));
  }

  public setDvrDurationSec(sec: number, persist = true): void {
    const clamped = Number.isFinite(sec) ? Math.max(5, Math.min(120, Math.round(sec))) : 30;
    this.dvrDurationSec = clamped;

    this.syncDockUI();
    this.updateDvrScrubberUI();
    this.updateFocusPillUI(this.runner.isFocused());

    if (persist) {
      void savePreferences({ dvrDurationSec: clamped }).catch((err) => {
        console.warn('[PlaytestStudioUI] Failed to persist DVR duration:', err);
      });
    }
  }

  public async scrubToDvrFrame(index: number): Promise<void> {
    const videoTrack = this.runner.getDvrVideoTrack();
    if (!videoTrack || videoTrack.chunks.length === 0) {
      return;
    }
    const clampedIdx = Math.max(0, Math.min(videoTrack.chunks.length - 1, Math.floor(index)));
    this.activeDvrIndex = clampedIdx;
    this.updateDvrScrubberUI();
    if (clampedIdx === videoTrack.chunks.length - 1) {
      const liveCanvas = this.runner.getFrozenCanvas();
      if (liveCanvas && liveCanvas.width > 0 && liveCanvas.height > 0) {
        this.annotator.loadBaseFromCanvas(liveCanvas);
        return;
      }
    }
    await this.h264Scrubber.decodeFrame(videoTrack, clampedIdx, (vf) => {
      this.annotator.loadBaseFromVideoFrame(vf, videoTrack.width, videoTrack.height);
    });
  }

  private updateDvrScrubberUI(): void {
    const slider = this.annotationBarEl.querySelector(
      '#dvr-scrubber-slider'
    ) as HTMLInputElement | null;
    const badge = this.annotationBarEl.querySelector('#dvr-frame-badge');
    const prevBtn = this.annotationBarEl.querySelector(
      '#btn-dvr-prev'
    ) as HTMLButtonElement | null;
    const nextBtn = this.annotationBarEl.querySelector(
      '#btn-dvr-next'
    ) as HTMLButtonElement | null;

    const total = this.getDvrTotalFrames();
    if (total === 0) {
      if (slider) {
        slider.min = '0';
        slider.max = '0';
        slider.value = '0';
        slider.disabled = true;
      }
      if (badge) {
        badge.textContent = '0.0s';
        badge.setAttribute('data-tip', 'Live (0.0s)');
      }
      if (prevBtn) prevBtn.disabled = true;
      if (nextBtn) nextBtn.disabled = true;
      return;
    }

    const clampedIdx = Math.max(0, Math.min(total - 1, this.activeDvrIndex));
    const relSec = this.getDvrRelativeSec(clampedIdx);

    if (slider) {
      slider.disabled = false;
      slider.min = '0';
      slider.max = String(total - 1);
      slider.value = String(clampedIdx);
    }
    if (prevBtn) prevBtn.disabled = clampedIdx <= 0;
    if (nextBtn) nextBtn.disabled = clampedIdx >= total - 1;

    if (badge && relSec !== null) {
      const shortLabel = relSec === 0 ? '0.0s' : `${relSec.toFixed(1)}s`;
      const fullTooltip =
        relSec === 0
          ? `Live (0.0s) · Frame ${clampedIdx + 1}/${total}`
          : `${relSec.toFixed(2)}s · Frame ${clampedIdx + 1}/${total}`;
      badge.textContent = shortLabel;
      badge.setAttribute('data-tip', fullTooltip);
    }
  }

  private selectAnnotationTool(tool: AnnotationTool): void {
    this.annotator.setTool(tool);
    const toolBtns = this.annotationBarEl.querySelectorAll('.ann-tool-btn');
    toolBtns.forEach((btn) => {
      const t = (btn as HTMLElement).dataset.tool;
      btn.setAttribute('aria-pressed', String(t === tool));
    });
  }

  private updateAnnotationControlsUI(): void {
    const undoBtn = this.annotationBarEl.querySelector(
      '#btn-ann-undo'
    ) as HTMLButtonElement | null;
    const redoBtn = this.annotationBarEl.querySelector(
      '#btn-ann-redo'
    ) as HTMLButtonElement | null;
    const clearBtn = this.annotationBarEl.querySelector(
      '#btn-ann-clear'
    ) as HTMLButtonElement | null;

    if (undoBtn) undoBtn.disabled = !this.annotator.canUndo();
    if (redoBtn) redoBtn.disabled = !this.annotator.canRedo();
    if (clearBtn) clearBtn.disabled = this.annotator.getShapes().length === 0;
  }

  private updateFocusPillUI(focused: boolean): void {
    if (!this.focusPillEl) return;

    if (this.runner.isPaused()) {
      this.focusPillEl.className = 'focus-status-pill paused';
      this.focusPillEl.innerHTML = `${ICONS.pause}<span>Paused · Annotate or Scrub DVR</span>`;
      return;
    }

    if (focused) {
      this.focusPillEl.className = 'focus-status-pill focused';
      this.focusPillEl.innerHTML =
        '<span class="focus-dot" aria-hidden="true"></span><span>Active (F8 / ` to Pause)</span>';
    } else {
      this.focusPillEl.className = 'focus-status-pill unfocused';
      this.focusPillEl.innerHTML = `${ICONS.gamepad}<span>Click to Focus Game</span>`;
    }
  }

  private updateLogsUI(logs: string[]): void {
    const badge = this.headerEl.querySelector('#logs-count-badge');
    if (badge) {
      badge.textContent = String(logs.length);
    }
    const chipLogsLabel = this.bugBarEl.querySelector('#chip-logs-label');
    if (chipLogsLabel) {
      chipLogsLabel.textContent = `Logs (${logs.length})`;
    }
    const pre = this.viewportEl.querySelector('#logs-drawer-content');
    if (pre) {
      pre.textContent =
        logs.length > 0 ? logs.join('\n') : 'No WASM console output recorded yet.';
      pre.scrollTop = pre.scrollHeight;
    }
  }

  public showReadyStateView(): void {
    this.runner.destroy();
    this.lastBuildFailure = null;
    this.annotationBarEl.classList.add('hidden');
    this.annotationStageEl.classList.add('hidden');
    this.gameStageEl.classList.add('hidden');
    this.errorStateEl.classList.add('hidden');
    this.readyStateEl.classList.remove('hidden');

    const pauseBtn = this.headerEl.querySelector('#btn-pause-toggle') as HTMLButtonElement | null;
    if (pauseBtn) {
      pauseBtn.disabled = true;
      pauseBtn.innerHTML = ICONS.pause;
      pauseBtn.setAttribute('aria-pressed', 'false');
      pauseBtn.setAttribute('data-tip', 'Pause & Open DVR');
      pauseBtn.setAttribute('aria-label', 'Pause and Open DVR (F8)');
    }

    this.setBuildButtonsLoading(false);
    this.updateHeaderInputsUI();
    this.syncDockUI();
  }

  private showActiveGameStage(): void {
    this.readyStateEl.classList.add('hidden');
    this.errorStateEl.classList.add('hidden');
    this.gameStageEl.classList.remove('hidden');
    this.syncDockUI();
  }

  private showBuildErrorView(failure: BuildWasmFailure): void {
    this.runner.destroy();
    this.annotationBarEl.classList.add('hidden');
    this.readyStateEl.classList.add('hidden');
    this.gameStageEl.classList.add('hidden');
    this.errorStateEl.classList.remove('hidden');

    const pauseBtn = this.headerEl.querySelector('#btn-pause-toggle') as HTMLButtonElement | null;
    if (pauseBtn) {
      pauseBtn.disabled = true;
      pauseBtn.setAttribute('aria-pressed', 'false');
    }

    const titleEl = this.viewportEl.querySelector('#error-state-title');
    const metaEl = this.viewportEl.querySelector('#error-state-meta');
    const preEl = this.viewportEl.querySelector('#error-state-traceback');

    if (titleEl) titleEl.textContent = failure.error || 'Go WASM Compilation Failed';
    if (metaEl) {
      metaEl.textContent = `${failure.workspace} · pkg ${failure.pkg} · exit ${failure.exitCode}`;
    }
    if (preEl) {
      preEl.textContent = failure.compilerOutput;
    }

    this.syncDockUI();
  }

  private showRuntimePanicView(panicMessage: string): void {
    const ws = getWorkspacePath() || '.';
    this.lastBuildFailure = {
      ok: false,
      status: 422,
      error: 'Go WASM Runtime Panic',
      compilerOutput: [panicMessage, '', ...this.runner.getConsoleLogs().slice(-30)].join('\n'),
      workspace: ws,
      pkg: this.activePkg,
      exitCode: 2,
    };
    this.showBuildErrorView(this.lastBuildFailure);
  }

  private getComposerElement(): HTMLTextAreaElement | null {
    return this.bugBarEl.querySelector('#bug-note-input') as HTMLTextAreaElement | null;
  }

  private clearComposer(): void {
    const composer = this.getComposerElement();
    if (composer) {
      composer.value = '';
      this.autoResizeComposer(composer);
    }
  }

  private async handleSendBuildErrorToChat(): Promise<void> {
    if (!this.lastBuildFailure) {
      return;
    }

    this.setDockBusy(true);
    const btn = this.viewportEl.querySelector('#btn-send-build-error') as HTMLButtonElement | null;
    if (btn) btn.disabled = true;

    try {
      const note = this.getComposerElement()?.value.trim() || '';
      await sendBuildErrorToChat({
        buildError: this.lastBuildFailure.compilerOutput,
        note,
        workspace: this.lastBuildFailure.workspace,
        pkg: this.lastBuildFailure.pkg,
      });

      this.clearComposer();
      StudioNotifier.success('Sent Go WASM error traceback to chat.');
    } catch (err: any) {
      StudioNotifier.error('Failed to send build error to chat', err?.message || String(err));
    } finally {
      this.setDockBusy(false);
      this.updateChatCapabilitiesUI();
    }
  }

  private async handleAttachBuildErrorToChat(): Promise<void> {
    if (!this.lastBuildFailure) {
      return;
    }

    this.setDockBusy(true);
    try {
      const note = this.getComposerElement()?.value.trim() || '';
      await attachBuildErrorToChat({
        buildError: this.lastBuildFailure.compilerOutput,
        note,
        workspace: this.lastBuildFailure.workspace,
        pkg: this.lastBuildFailure.pkg,
      });

      this.attachedSummary = `Build Error (${this.lastBuildFailure.pkg})`;
      this.clearComposer();
      StudioNotifier.success('Attached build error to your next chat message.');
    } catch (err: any) {
      StudioNotifier.error('Failed to attach build error', err?.message || String(err));
    } finally {
      this.setDockBusy(false);
    }
  }

  private async ensurePausedFrameLoaded(forceSync = false): Promise<void> {
    if (
      !forceSync &&
      this.runner.isPaused() &&
      this.getDvrTotalFrames() > 0 &&
      this.annotator.hasFrozenFrame()
    ) {
      return;
    }
    if (this.pauseSyncPromise) {
      await this.pauseSyncPromise;
      return;
    }

    const run = async () => {
      if (this.runner.isRunning() && !this.runner.isPaused()) {
        this.runner.setPaused(true);
      }
      await this.runner.syncDvrFromChild();
      this.activeDvrIndex = Math.max(0, this.getDvrTotalFrames() - 1);
      this.updateDvrScrubberUI();

      if (!this.annotator.hasFrozenFrame() || forceSync) {
        const liveCanvas = this.runner.getFrozenCanvas();
        if (liveCanvas && liveCanvas.width > 0 && liveCanvas.height > 0) {
          this.annotator.loadBaseFromCanvas(liveCanvas);
        } else {
          const videoTrack = this.runner.getDvrVideoTrack();
          if (videoTrack && videoTrack.chunks.length > 0) {
            await this.h264Scrubber.decodeFrame(videoTrack, this.activeDvrIndex, (vf) => {
              this.annotator.loadBaseFromVideoFrame(vf, videoTrack.width, videoTrack.height);
            });
          }
        }
      }
    };

    this.pauseSyncPromise = run().finally(() => {
      this.pauseSyncPromise = null;
    });
    await this.pauseSyncPromise;
  }

  private setDockBusy(busy: boolean, busyTarget?: 'attach' | 'send' | 'download', pct?: number): void {
    this.isDockBusy = busy;
    const attachBtn = this.bugBarEl.querySelector('#btn-dock-attach') as HTMLButtonElement | null;
    const sendBtn = this.bugBarEl.querySelector('#btn-dock-send') as HTMLButtonElement | null;
    const downloadBtn = this.bugBarEl.querySelector('#btn-dock-download') as HTMLButtonElement | null;

    if (!busy) {
      if (attachBtn) {
        attachBtn.innerHTML = `${ICONS.attach}<span class="dock-btn-label">Attach</span>`;
      }
      if (sendBtn) {
        sendBtn.innerHTML = `${ICONS.sendUp}<span class="dock-btn-label">Send</span>`;
      }
      if (downloadBtn) {
        downloadBtn.innerHTML = ICONS.download;
      }
    } else if (busyTarget) {
      const label = typeof pct === 'number' ? `${pct}%` : '...';
      if (busyTarget === 'attach' && attachBtn) {
        attachBtn.innerHTML = `${ICONS.spinner}<span class="dock-btn-label">${label}</span>`;
      } else if (busyTarget === 'send' && sendBtn) {
        sendBtn.innerHTML = `${ICONS.spinner}<span class="dock-btn-label">${label}</span>`;
      } else if (busyTarget === 'download' && downloadBtn) {
        downloadBtn.innerHTML = ICONS.spinner;
      }
    }

    this.syncDockUI();
  }

  private async buildDvrMp4(
    onProgress?: (encoded: number, total: number) => void
  ): Promise<{
    bytes: Uint8Array;
    width: number;
    height: number;
    frameCount: number;
    durationSec: number;
    fps: number;
    hasAudio: boolean;
  }> {
    await this.ensurePausedFrameLoaded();

    const shapes = this.annotator.getShapes();
    const baseDims = this.annotator.getDimensions();

    const videoTrack = this.runner.getDvrVideoTrack();
    if (videoTrack && videoTrack.chunks.length > 0) {
      const scaleX = baseDims.width > 0 ? videoTrack.width / baseDims.width : 1;
      const scaleY = baseDims.height > 0 ? videoTrack.height / baseDims.height : 1;

      const encoded = await exportDvrVideoTrackToMp4({
        videoTrack,
        endIndex: this.activeDvrIndex,
        maxDurationSec: this.dvrDurationSec,
        audio: this.runner.getDvrAudio(),
        holdDurationMs: shapes.length > 0 ? 1500 : 0,
        onDrawFinalFrame:
          shapes.length > 0
            ? (ctx) => {
                ctx.save();
                if (scaleX !== 1 || scaleY !== 1) {
                  ctx.scale(scaleX, scaleY);
                }
                for (const shape of shapes) {
                  this.annotator.renderShape(ctx, shape);
                }
                ctx.restore();
              }
            : undefined,
        onProgress,
      });

      return {
        bytes: encoded.bytes,
        width: encoded.width,
        height: encoded.height,
        frameCount: encoded.frameCount,
        durationSec: encoded.durationSec,
        fps: encoded.fps,
        hasAudio: encoded.hasAudio,
      };
    }

    const encoderErr = this.runner.getDvrEncoderError();
    if (encoderErr) {
      throw new Error(encoderErr);
    }

    const liveCanvas = this.runner.getFrozenCanvas();
    if (!liveCanvas || liveCanvas.width <= 0 || liveCanvas.height <= 0) {
      throw new Error('No live game canvas or 60 FPS DVR frames captured yet to encode MP4.');
    }
    const liveW = liveCanvas.width;
    const liveH = liveCanvas.height;
    let liveGameBounds = { x: 0, y: 0, width: liveW, height: liveH };
    const liveCtx = liveCanvas.getContext('2d');
    if (liveCtx) {
      const liveData = liveCtx.getImageData(0, 0, liveW, liveH);
      liveGameBounds = detectActiveViewportBounds(liveData.data, liveW, liveH);
    }

    const scaleX = baseDims.width > 0 ? liveW / baseDims.width : 1;
    const scaleY = baseDims.height > 0 ? liveH / baseDims.height : 1;
    const { crop, targetWidth, targetHeight } = computeVideoExportLayout({
      srcWidth: liveW,
      srcHeight: liveH,
      gameBounds: liveGameBounds,
    });

    const mp4Frames: Mp4FrameInput[] = [
      {
        source: liveCanvas,
        timestampMs: performance.now(),
        durationMs: shapes.length > 0 ? 1500 : 900,
      },
    ];

    const encoded = await encodeMp4Video({
      width: targetWidth,
      height: targetHeight,
      crop,
      frames: mp4Frames,
      audio: this.runner.getDvrAudio(),
      framerate: 60,
      onDrawFinalFrame:
        shapes.length > 0
          ? (ctx) => {
              ctx.save();
              if (scaleX !== 1 || scaleY !== 1) {
                ctx.scale(scaleX, scaleY);
              }
              for (const shape of shapes) {
                this.annotator.renderShape(ctx, shape);
              }
              ctx.restore();
            }
          : undefined,
      onProgress,
    });

    return {
      bytes: encoded.bytes,
      width: encoded.width,
      height: encoded.height,
      frameCount: encoded.frameCount,
      durationSec: encoded.durationSec,
      fps: encoded.fps,
      hasAudio: encoded.hasAudio,
    };
  }

  private async exportVideoBugPayload(busyTarget: 'attach' | 'send' | 'download') {
    const mp4Result = await this.buildDvrMp4((encoded, total) => {
      if (total > 0) {
        const pct = Math.min(100, Math.round((encoded / total) * 100));
        this.setDockBusy(true, busyTarget, pct);
      }
    });

    const note = this.getComposerElement()?.value.trim() || '';
    const consoleLogs = this.includeLogs ? this.runner.getConsoleLogs() : [];

    const relSec = this.getDvrRelativeSec(this.activeDvrIndex);
    const endOffset =
      relSec !== null
        ? relSec === 0
          ? 'live (0.0s)'
          : `${relSec.toFixed(2)}s`
        : 'live';

    const audioTag = mp4Result.hasAudio ? ' + AAC audio' : '';
    const filename = `playtest-clip-${Date.now()}.mp4`;
    return {
      filename,
      audioTag,
      mp4Result,
      payload: {
        filename,
        captureBytes: mp4Result.bytes,
        mimeType: 'video/mp4',
        note,
        consoleLogs,
        workspace: getWorkspacePath() || '.',
        pkg: this.activePkg,
        frameOffset: `${mp4Result.frameCount}f @ ${mp4Result.fps}fps (${mp4Result.durationSec}s DVR${audioTag} -> ${endOffset})`,
        resolution: `${mp4Result.width}x${mp4Result.height}`,
        width: mp4Result.width,
        height: mp4Result.height,
      },
    };
  }

  private async handleSendVideoToChat(): Promise<void> {
    this.setDockBusy(true, 'send');

    try {
      StudioNotifier.info(`Exporting ${this.dvrDurationSec}s 60 FPS DVR clip (.mp4)...`, 2200);
      const { filename, audioTag, mp4Result, payload } = await this.exportVideoBugPayload('send');
      const res = await sendBugToChat(payload);
      StudioNotifier.success(
        `Sent ${this.dvrDurationSec}s DVR MP4 "${res.filename || filename}" (${mp4Result.frameCount} frames @ ${mp4Result.fps}fps${audioTag}) to chat.`
      );
      this.clearComposer();
    } catch (err: any) {
      StudioNotifier.error(
        `Failed to encode or send ${this.dvrDurationSec}s DVR MP4`,
        err?.message || String(err)
      );
    } finally {
      this.setDockBusy(false);
    }
  }

  private async handleAttachVideoToChat(): Promise<void> {
    this.setDockBusy(true, 'attach');

    try {
      StudioNotifier.info(`Exporting ${this.dvrDurationSec}s 60 FPS DVR clip (.mp4) to attach...`, 2200);
      const { filename, audioTag, mp4Result, payload } = await this.exportVideoBugPayload('attach');
      const res = await attachBugToChat(payload);
      const logsSuffix = this.includeLogs ? ' + Logs' : '';
      this.attachedSummary = `${this.dvrDurationSec}s Clip${logsSuffix}`;
      StudioNotifier.success(
        `Attached ${this.dvrDurationSec}s DVR MP4 "${res.filename || filename}" (${mp4Result.frameCount} frames @ ${mp4Result.fps}fps${audioTag}).`
      );
      this.clearComposer();
    } catch (err: any) {
      StudioNotifier.error(
        `Failed to attach ${this.dvrDurationSec}s DVR MP4`,
        err?.message || String(err)
      );
    } finally {
      this.setDockBusy(false);
    }
  }

  private async handleDownloadVideo(): Promise<void> {
    if (!this.hostCaps.canDownloadFile || !this.runner.isRunning()) {
      return;
    }
    this.setDockBusy(true, 'download');

    try {
      StudioNotifier.info(`Exporting ${this.dvrDurationSec}s 60 FPS DVR clip (.mp4) to save...`, 2200);
      const { filename, audioTag, mp4Result, payload } = await this.exportVideoBugPayload('download');
      const res = await downloadCaptureFile(payload);
      if (res.cancelled) {
        StudioNotifier.info('MP4 save cancelled.', 2200);
        return;
      }
      StudioNotifier.success(
        `Saved ${this.dvrDurationSec}s DVR MP4 "${res.filename || filename}" (${mp4Result.frameCount} frames @ ${mp4Result.fps}fps${audioTag}).`
      );
    } catch (err: any) {
      StudioNotifier.error(
        `Failed to save ${this.dvrDurationSec}s DVR MP4`,
        err?.message || String(err)
      );
    } finally {
      this.setDockBusy(false);
    }
  }

  private async handleDownloadFrame(): Promise<void> {
    if (!this.hostCaps.canDownloadFile || !this.runner.isRunning()) {
      return;
    }
    this.setDockBusy(true, 'download');

    try {
      await this.ensurePausedFrameLoaded();
      const { filename, params } = this.collectFrameBugPayload();
      const res = await downloadCaptureFile(params);
      if (res.cancelled) {
        StudioNotifier.info('Frame save cancelled.', 2200);
        return;
      }
      StudioNotifier.success(`Saved "${res.filename || filename}".`);
    } catch (err: any) {
      StudioNotifier.error('Failed to save annotated frame', err?.message || String(err));
    } finally {
      this.setDockBusy(false);
    }
  }

  private collectFrameBugPayload() {
    const note = this.getComposerElement()?.value.trim() || '';
    const consoleLogs = this.includeLogs ? this.runner.getConsoleLogs() : [];

    const smartExport = this.annotator.exportSmartComposite();
    const relSec = this.getDvrRelativeSec(this.activeDvrIndex);
    const frameOffset =
      relSec !== null
        ? relSec === 0
          ? 'live (0.0s)'
          : `${relSec.toFixed(2)}s`
        : 'live';

    const filename = `playtest-bug-${Date.now()}.png`;
    return {
      filename,
      params: {
        filename,
        imageDataUrl: smartExport.dataUrl,
        note,
        consoleLogs,
        workspace: getWorkspacePath() || '.',
        pkg: this.activePkg,
        frameOffset,
        resolution: `${smartExport.width}x${smartExport.height}`,
        width: smartExport.width,
        height: smartExport.height,
      },
    };
  }

  private async handleAttachBugToChat(): Promise<void> {
    this.setDockBusy(true, 'attach');

    try {
      await this.ensurePausedFrameLoaded();
      const { filename, params } = this.collectFrameBugPayload();
      const res = await attachBugToChat(params);
      const logsSuffix = this.includeLogs ? ' + Logs' : '';
      this.attachedSummary = `Frame${logsSuffix}`;
      StudioNotifier.success(`Attached "${res.filename || filename}" to your next chat message.`);
      this.clearComposer();
    } catch (err: any) {
      StudioNotifier.error('Failed to attach frame to chat context', err?.message || String(err));
    } finally {
      this.setDockBusy(false);
    }
  }

  private async handleSendBugToChat(): Promise<void> {
    this.setDockBusy(true, 'send');

    try {
      await this.ensurePausedFrameLoaded();
      const { filename, params } = this.collectFrameBugPayload();
      const res = await sendBugToChat(params);
      StudioNotifier.success(`Sent "${res.filename || filename}" to chat.`);
      this.clearComposer();
    } catch (err: any) {
      StudioNotifier.error('Failed to send annotated frame', err?.message || String(err));
    } finally {
      this.setDockBusy(false);
    }
  }

  private setBuildButtonsLoading(loading: boolean): void {
    const headerBtn = this.headerEl.querySelector('#btn-build-run') as HTMLButtonElement | null;
    const readyBtn = this.viewportEl.querySelector('#btn-ready-build') as HTMLButtonElement | null;

    if (headerBtn) {
      headerBtn.disabled = loading;
      if (loading) {
        headerBtn.innerHTML = ICONS.spinner;
        headerBtn.setAttribute('data-tip', 'Compiling Go WASM...');
        headerBtn.setAttribute('aria-label', 'Compiling Go WASM');
      } else if (this.runner.isRunning()) {
        headerBtn.innerHTML = ICONS.rebuild;
        headerBtn.setAttribute('data-tip', 'Rebuild & Relaunch WASM');
        headerBtn.setAttribute('aria-label', 'Rebuild and Relaunch WASM');
      } else {
        headerBtn.innerHTML = ICONS.play;
        headerBtn.setAttribute('data-tip', 'Compile & Run Go WASM');
        headerBtn.setAttribute('aria-label', 'Compile and Run Go WASM');
      }
    }

    if (readyBtn) {
      readyBtn.disabled = loading;
      readyBtn.innerHTML = loading
        ? `${ICONS.spinner}<span>Building...</span>`
        : `${ICONS.play}<span>Run Game</span>`;
    }
  }

  private updateHeaderInputsUI(): void {
    const ws = getWorkspacePath();
    const readyWsInput = this.viewportEl.querySelector(
      '#ready-workspace-input'
    ) as HTMLInputElement | null;
    if (readyWsInput && readyWsInput.value !== ws) {
      readyWsInput.value = ws;
    }
    const projectPillEl = this.headerEl.querySelector(
      '#playtest-project-label'
    ) as HTMLElement | null;
    const projectTextEl = this.headerEl.querySelector(
      '#playtest-project-text'
    ) as HTMLElement | null;
    if (projectTextEl) {
      projectTextEl.textContent = this.formatProjectBadgeLabel(ws, this.activePkg);
    }
    if (projectPillEl) {
      const tip = ws
        ? `${ws} (${this.activePkg || '.'})`
        : 'Open a Go Ebitengine project';
      projectPillEl.setAttribute('data-tip', tip);
      projectPillEl.setAttribute('aria-label', `Project: ${tip}`);
    }
  }

  private escapeHtml(str: string): string {
    return escapeHtmlStatic(str);
  }

  private escapeAttr(str: string): string {
    return escapeHtmlStatic(str).replace(/'/g, '&#39;');
  }
}
