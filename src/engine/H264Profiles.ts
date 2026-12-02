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

export const H264_LEVELS = [
  { code: '1f', maxMacroblocks: 3600, maxMbPerSec: 108000 }, // L3.1
  { code: '28', maxMacroblocks: 8192, maxMbPerSec: 245760 }, // L4.0
  { code: '2a', maxMacroblocks: 8704, maxMbPerSec: 522240 }, // L4.2
  { code: '33', maxMacroblocks: 36864, maxMbPerSec: 983040 }, // L5.1
  { code: '34', maxMacroblocks: Infinity, maxMbPerSec: Infinity }, // L5.2
] as const;

export const EXPORT_H264_PROFILES = ['4200', '42e0', '4d00', '6400'] as const;
export const LIVE_H264_PROFILES = ['42e0', '4d00', '6400', '4200'] as const;

/**
 * Returns ordered H.264 AVC codec strings starting at the minimum H.264 level
 * required for the requested resolution and framerate.
 */
export function getH264CodecCandidates(
  width: number,
  height: number,
  framerate: number,
  profiles: readonly string[] = EXPORT_H264_PROFILES
): string[] {
  const macroblocks = Math.ceil(Math.max(1, width) / 16) * Math.ceil(Math.max(1, height) / 16);
  const mbPerSec = macroblocks * Math.max(1, framerate);

  let startIdx = H264_LEVELS.length - 1;
  for (let i = 0; i < H264_LEVELS.length; i++) {
    const level = H264_LEVELS[i];
    if (macroblocks <= level.maxMacroblocks && mbPerSec <= level.maxMbPerSec) {
      startIdx = i;
      break;
    }
  }

  const candidates: string[] = [];
  for (let i = startIdx; i < H264_LEVELS.length; i++) {
    const levelCode = H264_LEVELS[i].code;
    for (const profile of profiles) {
      candidates.push(`avc1.${profile}${levelCode}`);
    }
  }
  return candidates;
}
