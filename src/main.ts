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

import './style.css';
import { PlaytestStudioUI, StudioNotifier } from './ui/PlaytestStudioUI.ts';
import {
  connectMcpApp,
  reconnectMcpApp,
  type ConnectMcpAppHandlers,
} from './utils/mcpApp.ts';
import {
  fetchPlaytestSessionState,
  type OpenPlaytestPayload,
} from './utils/api.ts';

async function syncPlaytestSession(ui: PlaytestStudioUI): Promise<void> {
  const state = await fetchPlaytestSessionState();
  ui.applyPlaytestState(state);
}

async function initGameStudio(): Promise<void> {
  try {
    document.title = 'Game Dev Studio';
    document.body.classList.add('studio-container');

    const appRootEl = document.getElementById('app-root');

    const headerEl = document.getElementById('header-bar');
    const annotationBarEl = document.getElementById('annotation-bar');
    const viewportEl = document.getElementById('viewport-container');
    const bugBarEl = document.getElementById('bug-report-bar');

    if (!appRootEl || !headerEl || !annotationBarEl || !viewportEl || !bugBarEl) {
      throw new Error(
        'Required DOM containers not found for Game Dev Studio. Missing: ' +
          [
            !appRootEl && '#app-root',
            !headerEl && '#header-bar',
            !annotationBarEl && '#annotation-bar',
            !viewportEl && '#viewport-container',
            !bugBarEl && '#bug-report-bar',
          ]
            .filter(Boolean)
            .join(', ')
      );
    }

    const ui = new PlaytestStudioUI({
      headerEl,
      annotationBarEl,
      viewportEl,
      bugBarEl,
    });

    const handlers: ConnectMcpAppHandlers = {
      onToolInput: (args) => {
        if (typeof args.workspace === 'string' && args.workspace.trim()) {
          ui.applyOpenPlaytestPayload({
            workspace: args.workspace,
            pkg: typeof args.pkg === 'string' ? args.pkg : undefined,
          });
        }
      },
      onToolResult: (structured) => {
        ui.applyOpenPlaytestPayload(structured as OpenPlaytestPayload);
      },
      onHostCapabilitiesChange: (nextCaps) => {
        ui.setHostCapabilities(nextCaps);
      },
      onTeardown: () => {
        ui.teardown();
      },
    };

    StudioNotifier.setRecoveryHandler(async () => {
      ui.resetStudioState();
      const nextCaps = await reconnectMcpApp(handlers);
      ui.setHostCapabilities(nextCaps);
      if (nextCaps.canCallServerTools) {
        await syncPlaytestSession(ui);
      }
      StudioNotifier.info('Session state refreshed.', 2500);
    });

    const caps = await connectMcpApp(handlers);
    ui.setHostCapabilities(caps);
    if (caps.canCallServerTools) {
      await syncPlaytestSession(ui);
    }
  } catch (err: unknown) {
    console.error('[Game Dev Studio] Initialization error:', err);
    StudioNotifier.fatal('Game Dev Studio Initialization Failed', err);
  }
}

if (document.readyState === 'loading') {
  window.addEventListener('DOMContentLoaded', () => void initGameStudio(), { once: true });
} else {
  void initGameStudio();
}

window.addEventListener('error', (event) => {
  console.error('[Game Dev Studio] Uncaught Window Error:', event);
  StudioNotifier.fatal('Uncaught Runtime Error', event.error || event.message);
});

window.addEventListener('unhandledrejection', (event) => {
  console.error('[Game Dev Studio] Unhandled Promise Rejection:', event);
  StudioNotifier.fatal('Unhandled Promise Rejection', event.reason);
});
