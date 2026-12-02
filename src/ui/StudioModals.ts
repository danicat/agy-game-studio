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
  fetchFsInfo,
  fetchFsList,
  type EnvStatus,
  type FsInfoResponse,
} from '../utils/api.ts';
import type { StudioThemePreference } from '../utils/mcpApp.ts';
import { StudioNotifier } from './PlaytestStudioUI.ts';
import { ICONS, renderBrandLogoSvg } from './icons.ts';

export interface StudioProjectModalOptions {
  currentWorkspace: string;
  currentPkg?: string;
  onSelectProject: (workspacePath: string, pkg: string) => void | Promise<void>;
}

export interface StudioSettingsDialogOptions {
  workspace: string;
  pkg: string;
  packages: string[];
  dvrDurationSec: number;
  muted: boolean;
  theme: StudioThemePreference;
  envStatus?: EnvStatus;
  refreshEnvStatus?: () => Promise<EnvStatus | undefined>;
  onPkgChange: (pkg: string) => Promise<void> | void;
  onDvrDurationChange: (sec: number) => Promise<void> | void;
  onMutedChange: (muted: boolean) => Promise<void> | void;
  onThemeChange: (theme: StudioThemePreference) => Promise<void> | void;
}

function escapeHtml(str: string): string {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function escapeAttr(str: string): string {
  return escapeHtml(str).replace(/'/g, '&#39;');
}

function workspaceBaseName(workspacePath: string): string {
  const trimmed = (workspacePath || '').trim().replace(/\/+$/, '');
  if (!trimmed) return 'No workspace';
  const parts = trimmed.split('/').filter(Boolean);
  return parts[parts.length - 1] || trimmed;
}

function renderQuickDirPills(
  container: HTMLElement,
  info: FsInfoResponse,
  onSelectDir: (dirPath: string) => void
): void {
  const quickDirs: Array<{ label: string; path: string }> = [];
  if (info.workspaceDir) quickDirs.push({ label: 'Workspace', path: info.workspaceDir });
  if (info.defaultDir && info.defaultDir !== info.workspaceDir) {
    quickDirs.push({ label: 'Projects', path: info.defaultDir });
  }
  if (info.downloadsDir) quickDirs.push({ label: 'Downloads', path: info.downloadsDir });
  if (info.desktopDir) quickDirs.push({ label: 'Desktop', path: info.desktopDir });

  container.innerHTML = '';
  for (const q of quickDirs) {
    const pill = document.createElement('button');
    pill.type = 'button';
    pill.className = 'btn btn-outline project-quick-pill';
    pill.textContent = q.label;
    pill.setAttribute('aria-label', `${q.label}: ${q.path}`);
    pill.addEventListener('click', () => onSelectDir(q.path));
    container.appendChild(pill);
  }
}

/**
 * Native <dialog closedby="any"> Settings dialog (Cmd+,) implementing the 3-Layer
 * Configuration Boundary:
 *   1. Environment (Read-only host/MCP env & Go WASM toolchain readiness)
 *   2. Workspace (<repo>): Active Go package, rolling DVR duration, default audio mute
 *   3. Appearance: Theme (Follow Host | Light | Dark)
 */
export function openStudioSettingsDialog(options: StudioSettingsDialogOptions): void {
  const existing = document.getElementById('studio-settings-dialog') as HTMLDialogElement | null;
  if (existing) {
    existing.close();
    existing.remove();
  }

  const dialog = document.createElement('dialog');
  dialog.id = 'studio-settings-dialog';
  dialog.className = 'studio-dialog';
  dialog.setAttribute('closedby', 'any');
  dialog.setAttribute('aria-labelledby', 'studio-settings-title');

  const wsName = workspaceBaseName(options.workspace);
  const env = options.envStatus;
  const genAiMode = env?.genAiMode || 'Checking...';
  const genAiOk = Boolean(env?.genAiConfigured);
  const genAiDetail =
    env?.genAiDetail ||
    'Managed by your system environment or Antigravity config.';
  const goToolchain = env?.goToolchain || 'Checking...';
  const wasmReady = env?.wasmReady ?? false;

  const pkgChoices =
    options.packages && options.packages.length > 0
      ? options.packages.includes(options.pkg)
        ? options.packages
        : [options.pkg || '.', ...options.packages]
      : [options.pkg || '.'];

  const dvrChoices = [10, 30, 60, 120];
  let currentDvr = options.dvrDurationSec;
  let currentTheme = options.theme;

  dialog.innerHTML = `
    <div class="dialog-header">
      <div class="dialog-title" id="studio-settings-title">
        ${renderBrandLogoSvg(18, 'set')}
        <span>Game Dev Studio Settings</span>
      </div>
      <button type="button" class="icon-btn" id="btn-settings-close" aria-label="Close settings">
        ${ICONS.close}
      </button>
    </div>

    <div class="dialog-body">
      <section class="settings-section" aria-label="Account and tools">
        <div class="settings-section-title">Account &amp; Tools</div>
        <div class="env-status-card">
          <div class="env-status-row">
            <span class="env-status-label">AI Art &amp; Music</span>
            <span id="settings-genai-pill" class="env-status-pill ${genAiOk ? 'ok' : ''}">${escapeHtml(genAiMode)}</span>
          </div>
          <div class="env-status-row">
            <span class="env-status-label">Go Compiler</span>
            <span id="settings-go-pill" class="env-status-pill ${wasmReady ? 'ok' : 'warn'}">${escapeHtml(goToolchain)}</span>
          </div>
          <p id="settings-genai-detail" class="env-status-hint">${escapeHtml(genAiDetail)}</p>
        </div>
      </section>

      <hr class="settings-divider" />

      <section class="settings-section" aria-label="Project settings">
        <div class="settings-section-title">Project (${escapeHtml(wsName)})</div>

        <label class="settings-row">
          <span>Game package</span>
          <select id="settings-pkg-select" class="select-compact" aria-label="Game package">
            ${pkgChoices
              .map(
                (p) =>
                  `<option value="${escapeAttr(p)}" ${p === options.pkg ? 'selected' : ''}>${escapeHtml(p)}</option>`
              )
              .join('')}
          </select>
        </label>

        <div class="settings-row">
          <span>Replay clip length</span>
          <div class="seg-control" role="group" aria-label="Replay clip length">
            ${dvrChoices
              .map(
                (sec) =>
                  `<button type="button" class="seg-btn mono" data-dvr-sec="${sec}" aria-pressed="${String(currentDvr === sec)}">${sec}s</button>`
              )
              .join('')}
          </div>
        </div>

        <label class="settings-row">
          <span>Start muted</span>
          <input type="checkbox" id="settings-muted-checkbox" class="settings-checkbox" ${options.muted ? 'checked' : ''} />
        </label>
      </section>

      <hr class="settings-divider" />

      <section class="settings-section" aria-label="Appearance">
        <div class="settings-section-title">Appearance</div>
        <div class="settings-row">
          <span>Theme</span>
          <div class="seg-control" role="group" aria-label="Theme preference">
            <button type="button" class="seg-btn" data-theme-pref="host" aria-pressed="${String(currentTheme === 'host')}">Follow Host</button>
            <button type="button" class="seg-btn" data-theme-pref="light" aria-pressed="${String(currentTheme === 'light')}">Light</button>
            <button type="button" class="seg-btn" data-theme-pref="dark" aria-pressed="${String(currentTheme === 'dark')}">Dark</button>
          </div>
        </div>
      </section>
    </div>

    <div class="dialog-footer">
      <div class="dialog-save-status" id="settings-save-status">
        ${ICONS.check}
        <span id="settings-save-status-text">Saved</span>
      </div>
      <button type="button" class="btn btn-sm btn-primary" id="btn-settings-done">Done</button>
    </div>
  `;

  document.body.appendChild(dialog);

  const statusTextEl = dialog.querySelector('#settings-save-status-text') as HTMLElement | null;
  const setStatus = (msg: string) => {
    if (statusTextEl) statusTextEl.textContent = msg;
  };

  const applyEnvStatus = (nextEnv: EnvStatus | undefined) => {
    if (!nextEnv || !dialog.isConnected) return;
    const genAiPill = dialog.querySelector('#settings-genai-pill');
    const goPill = dialog.querySelector('#settings-go-pill');
    const detailEl = dialog.querySelector('#settings-genai-detail');
    if (genAiPill) {
      genAiPill.textContent = nextEnv.genAiMode;
      genAiPill.className = `env-status-pill ${nextEnv.genAiConfigured ? 'ok' : ''}`;
    }
    if (goPill) {
      goPill.textContent = nextEnv.goToolchain;
      goPill.className = `env-status-pill ${nextEnv.wasmReady ? 'ok' : 'warn'}`;
    }
    if (detailEl) {
      detailEl.textContent = nextEnv.genAiDetail;
    }
  };

  const cleanup = () => {
    dialog.remove();
  };

  dialog.addEventListener('close', cleanup, { once: true });
  dialog.addEventListener('click', (e) => {
    if (e.target === dialog) {
      dialog.close();
    }
  });

  dialog.querySelector('#btn-settings-close')?.addEventListener('click', () => dialog.close());
  dialog.querySelector('#btn-settings-done')?.addEventListener('click', () => dialog.close());

  const pkgSelect = dialog.querySelector('#settings-pkg-select') as HTMLSelectElement | null;
  pkgSelect?.addEventListener('change', async () => {
    setStatus('Saving...');
    try {
      await options.onPkgChange(pkgSelect.value);
      setStatus('Saved');
    } catch (err: any) {
      setStatus('Save failed');
      StudioNotifier.error('Failed to update package preference', err?.message || String(err));
    }
  });

  const dvrButtons = dialog.querySelectorAll<HTMLButtonElement>('[data-dvr-sec]');
  dvrButtons.forEach((btn) => {
    btn.addEventListener('click', async () => {
      const sec = Number.parseInt(btn.dataset.dvrSec || '30', 10);
      if (!Number.isFinite(sec)) return;
      currentDvr = sec;
      dvrButtons.forEach((b) =>
        b.setAttribute('aria-pressed', String(Number.parseInt(b.dataset.dvrSec || '0', 10) === currentDvr))
      );
      setStatus('Saving...');
      try {
        await options.onDvrDurationChange(sec);
        setStatus('Saved');
      } catch (err: any) {
        setStatus('Save failed');
        StudioNotifier.error('Failed to update replay clip length', err?.message || String(err));
      }
    });
  });

  const mutedCheckbox = dialog.querySelector('#settings-muted-checkbox') as HTMLInputElement | null;
  mutedCheckbox?.addEventListener('change', async () => {
    setStatus('Saving...');
    try {
      await options.onMutedChange(mutedCheckbox.checked);
      setStatus('Saved');
    } catch (err: any) {
      setStatus('Save failed');
      StudioNotifier.error('Failed to update mute setting', err?.message || String(err));
    }
  });

  const themeButtons = dialog.querySelectorAll<HTMLButtonElement>('[data-theme-pref]');
  themeButtons.forEach((btn) => {
    btn.addEventListener('click', async () => {
      const pref = (btn.dataset.themePref || 'host') as StudioThemePreference;
      currentTheme = pref;
      themeButtons.forEach((b) =>
        b.setAttribute('aria-pressed', String(b.dataset.themePref === currentTheme))
      );
      setStatus('Saving...');
      try {
        await options.onThemeChange(pref);
        setStatus('Saved');
      } catch (err: any) {
        setStatus('Save failed');
        StudioNotifier.error('Failed to update theme preference', err?.message || String(err));
      }
    });
  });

  dialog.showModal();

  if (options.refreshEnvStatus) {
    void options.refreshEnvStatus().then(applyEnvStatus).catch(() => {});
  }
}

/**
 * Project and runnable Go package picker for the Playtest Side Pane.
 * Uses playtest_fs_info and playtest_fs_list to browse directories and discover runnable main packages.
 */
export function openStudioProjectModal(options: StudioProjectModalOptions): void {
  const existing = document.getElementById('studio-project-modal-dialog') as HTMLDialogElement | null;
  if (existing) {
    existing.close();
    existing.remove();
  }

  const initialDir = options.currentWorkspace || getWorkspacePath() || '';
  let selectedPkg = options.currentPkg || '.';

  const dialog = document.createElement('dialog');
  dialog.id = 'studio-project-modal-dialog';
  dialog.className = 'studio-dialog project-modal-dialog';
  dialog.setAttribute('closedby', 'any');
  dialog.setAttribute('aria-labelledby', 'studio-project-modal-title');

  dialog.innerHTML = `
    <div class="dialog-header">
      <div class="dialog-title" id="studio-project-modal-title">
        ${renderBrandLogoSvg(18, 'proj')}
        <span>Open Go / Ebitengine Project</span>
      </div>
      <button type="button" class="icon-btn" id="studio-proj-close-btn" aria-label="Close project picker">
        ${ICONS.close}
      </button>
    </div>

    <div class="dialog-body">
      <div class="project-field-group">
        <div class="project-label-row">
          <span class="settings-section-title">Project Directory</span>
          <div id="studio-proj-dir-pills" class="project-quick-pills"></div>
        </div>
        <div class="project-path-row">
          <input
            type="text"
            id="studio-proj-dir-input"
            class="input-text project-path-input"
            value="${escapeAttr(initialDir)}"
            placeholder="/path/to/ebitengine-game"
            spellcheck="false"
          />
          <button type="button" id="studio-proj-up-btn" class="btn btn-sm btn-outline" aria-label="Parent directory">
            ${ICONS.folderUp}<span>Up</span>
          </button>
          <button type="button" id="studio-proj-go-btn" class="btn btn-sm btn-outline">Inspect</button>
        </div>
      </div>

      <div id="studio-proj-status" class="project-status-banner">
        Checking Go module &amp; runnable packages...
      </div>

      <div class="project-field-group">
        <span class="settings-section-title">Subfolders</span>
        <div id="studio-proj-folders-list" class="project-folders-list">
          <div class="project-list-placeholder">Loading folders...</div>
        </div>
      </div>

      <div class="project-field-group">
        <span class="settings-section-title">Runnable Go Package</span>
        <select id="studio-proj-pkg-select" class="select-compact project-pkg-select">
          <option value="${escapeAttr(selectedPkg)}">${escapeHtml(selectedPkg)}</option>
        </select>
      </div>
    </div>

    <div class="dialog-footer">
      <span class="dialog-save-status">Select a Go module directory</span>
      <div class="dock-actions">
        <button type="button" id="studio-proj-cancel-btn" class="btn btn-sm btn-outline">Cancel</button>
        <button type="button" id="studio-proj-open-btn" class="btn btn-sm btn-primary">Open Project</button>
      </div>
    </div>
  `;

  document.body.appendChild(dialog);

  let currentParentDir: string | null = null;

  dialog.addEventListener('close', () => dialog.remove(), { once: true });
  dialog.addEventListener('click', (e) => {
    if (e.target === dialog) dialog.close();
  });

  dialog.querySelector('#studio-proj-close-btn')?.addEventListener('click', () => dialog.close());
  dialog.querySelector('#studio-proj-cancel-btn')?.addEventListener('click', () => dialog.close());

  const dirInput = dialog.querySelector('#studio-proj-dir-input') as HTMLInputElement;
  const statusEl = dialog.querySelector('#studio-proj-status') as HTMLElement;
  const foldersListEl = dialog.querySelector('#studio-proj-folders-list') as HTMLElement;
  const pkgSelect = dialog.querySelector('#studio-proj-pkg-select') as HTMLSelectElement;
  const pillsEl = dialog.querySelector('#studio-proj-dir-pills') as HTMLElement;
  const upBtn = dialog.querySelector('#studio-proj-up-btn') as HTMLButtonElement;
  const goBtn = dialog.querySelector('#studio-proj-go-btn') as HTMLButtonElement;
  const openBtn = dialog.querySelector('#studio-proj-open-btn') as HTMLButtonElement;

  const inspectProjectDirectory = async (dirPath: string) => {
    foldersListEl.innerHTML = `<div class="project-list-placeholder">Scanning ${escapeHtml(dirPath || 'workspace')}...</div>`;
    try {
      const listData = await fetchFsList(dirPath);

      dirInput.value = listData.dir;
      currentParentDir = listData.parentDir;
      upBtn.disabled = !currentParentDir;

      const pkgs = listData.packages && listData.packages.length > 0 ? listData.packages : ['.'];
      pkgSelect.innerHTML = pkgs
        .map((p) => `<option value="${escapeAttr(p)}">${escapeHtml(p)}</option>`)
        .join('');
      if (pkgs.includes(selectedPkg)) {
        pkgSelect.value = selectedPkg;
      } else {
        selectedPkg = listData.defaultPkg || pkgs[0] || '.';
        pkgSelect.value = selectedPkg;
      }

      statusEl.className = listData.hasGoMod
        ? 'project-status-banner ok'
        : 'project-status-banner';
      statusEl.innerHTML = listData.hasGoMod
        ? `${ICONS.check}<span>Go project detected (${pkgs.length} runnable package${pkgs.length === 1 ? '' : 's'}: ${escapeHtml(pkgs.join(', '))})</span>`
        : `${ICONS.info}<span>No go.mod in this folder. Select a subfolder below or open anyway.</span>`;

      foldersListEl.innerHTML = '';
      if (listData.directories.length === 0) {
        const emptyEl = document.createElement('div');
        emptyEl.className = 'project-list-placeholder';
        emptyEl.textContent = 'No subdirectories in this folder.';
        foldersListEl.appendChild(emptyEl);
        return;
      }

      for (const dirEntry of listData.directories) {
        const row = document.createElement('button');
        row.type = 'button';
        row.className = 'project-folder-row';
        row.innerHTML = `
          <span class="project-folder-name">
            ${ICONS.folder}
            <span>${escapeHtml(dirEntry.name)}</span>
          </span>
          <span class="project-folder-meta">
            ${dirEntry.hasGoMod ? '<span class="gomod-badge">go.mod</span>' : ''}
            ${ICONS.chevronRight}
          </span>
        `;
        row.addEventListener('click', () => {
          void inspectProjectDirectory(dirEntry.path);
        });
        foldersListEl.appendChild(row);
      }
    } catch (err: any) {
      statusEl.className = 'project-status-banner error';
      statusEl.innerHTML = `${ICONS.alert}<span>${escapeHtml(err?.message || String(err))}</span>`;
      foldersListEl.innerHTML = `<div class="project-list-placeholder error">${escapeHtml(err?.message || String(err))}</div>`;
    }
  };

  upBtn.addEventListener('click', () => {
    if (currentParentDir) {
      void inspectProjectDirectory(currentParentDir);
    }
  });

  goBtn.addEventListener('click', () => {
    void inspectProjectDirectory(dirInput.value.trim());
  });

  dirInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      void inspectProjectDirectory(dirInput.value.trim());
    }
  });

  openBtn.addEventListener('click', async () => {
    const ws = dirInput.value.trim();
    const pkg = pkgSelect.value.trim() || '.';
    if (!ws) {
      StudioNotifier.error('Missing Project Directory', 'Enter or select a Go project directory.');
      return;
    }
    openBtn.disabled = true;
    try {
      await options.onSelectProject(ws, pkg);
      dialog.close();
    } catch (err: any) {
      StudioNotifier.error('Failed to Open Project', err?.message || String(err));
    } finally {
      openBtn.disabled = false;
    }
  });

  dialog.showModal();

  void (async () => {
    try {
      const info = await fetchFsInfo();
      const startDir = initialDir || info.workspaceDir || info.defaultDir;
      renderQuickDirPills(pillsEl, info, (pickedDir) => {
        dirInput.value = pickedDir;
        void inspectProjectDirectory(pickedDir);
      });
      await inspectProjectDirectory(startDir);
    } catch {
      await inspectProjectDirectory(initialDir);
    }
  })();
}
