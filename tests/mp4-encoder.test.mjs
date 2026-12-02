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

import test from 'node:test';
import assert from 'node:assert/strict';
import {
  toEvenDimension,
  sliceAudioForWindow,
  sliceDvrVideoTrackForWindow,
  muxEncodedSamplesToMp4,
  getH264CodecCandidates,
  computeVideoBitrate,
  computeVideoExportLayout,
} from '../src/engine/Mp4Encoder.ts';

test('toEvenDimension rounds dimensions up to even yuv420p sizes', () => {
  assert.equal(toEvenDimension(1), 16);
  assert.equal(toEvenDimension(17), 18);
  assert.equal(toEvenDimension(320), 320);
  assert.equal(toEvenDimension(321), 322);
});

test('sliceAudioForWindow aligns stereo PCM to video window and rejects digital silence', () => {
  const sr = 44100;
  const total = sr; // 1.0s
  const left = new Float32Array(total);
  const right = new Float32Array(total);
  for (let i = 0; i < total; i++) {
    left[i] = Math.sin((2 * Math.PI * 440 * i) / sr) * 0.25;
    right[i] = -left[i];
  }

  const sliced = sliceAudioForWindow(
    {
      left,
      right,
      sampleRate: sr,
      startTimestampMs: 1000,
      endTimestampMs: 2000,
    },
    1250,
    0.5
  );
  assert.ok(sliced, 'Expected non-null sliced audio buffer');
  assert.equal(sliced.sampleRate, sr);
  assert.equal(sliced.left.length, Math.round(0.5 * sr));
  // Sample 0 of sliced buffer should align with 0.25s = sample 11025
  const alignedIdx = Math.round(0.25 * sr);
  assert.ok(Math.abs(sliced.left[0] - left[alignedIdx]) < 1e-6);

  const silent = sliceAudioForWindow(
    {
      left: new Float32Array(sr),
      right: new Float32Array(sr),
      sampleRate: sr,
      startTimestampMs: 1000,
      endTimestampMs: 2000,
    },
    1000,
    0.5
  );
  assert.equal(silent, null, 'Expected null when audio track is purely silent');
});

test('muxEncodedSamplesToMp4 produces fast-start ISO BMFF MP4 with ftyp, moov, avc1, and mp4a boxes', () => {
  const avcDescription = new Uint8Array([
    1, 0x42, 0xc0, 0x1e, 0xff, 0xe1, 0x00, 0x04, 0x67, 0x42, 0xc0, 0x1e, 0x01, 0x00, 0x02, 0x68, 0xce,
  ]);
  const aacDescription = new Uint8Array([0x12, 0x10]);

  const bytes = muxEncodedSamplesToMp4({
    width: 320,
    height: 180,
    framerate: 25,
    videoChunks: [
      {
        data: new Uint8Array([0x00, 0x00, 0x00, 0x04, 0x65, 0x88, 0x84, 0x21]),
        type: 'key',
        timestampUs: 0,
        durationUs: 40_000,
        decoderConfig: {
          codec: 'avc1.42c01e',
          codedWidth: 320,
          codedHeight: 180,
          description: avcDescription,
        },
      },
      {
        data: new Uint8Array([0x00, 0x00, 0x00, 0x04, 0x41, 0x9a, 0x22, 0x11]),
        type: 'delta',
        timestampUs: 40_000,
        durationUs: 40_000,
      },
    ],
    audio: {
      sampleRate: 44100,
      numberOfChannels: 2,
      chunks: [
        {
          data: new Uint8Array([0x21, 0x10, 0x04, 0x60, 0x8c, 0x1c]),
          type: 'key',
          timestampUs: 0,
          durationUs: 23_219,
          decoderConfig: {
            codec: 'mp4a.40.2',
            numberOfChannels: 2,
            sampleRate: 44100,
            description: aacDescription,
          },
        },
      ],
    },
  });

  const latin1 = Buffer.from(bytes).toString('latin1');
  assert.ok(latin1.includes('ftyp'), 'MP4 must contain ftyp box');
  assert.ok(latin1.includes('moov'), 'MP4 must contain moov box');
  assert.ok(latin1.includes('avc1'), 'MP4 must contain avc1 H.264 track box');
  assert.ok(latin1.includes('mp4a'), 'MP4 must contain mp4a AAC track box');
  assert.ok(bytes instanceof Uint8Array && bytes.byteLength > 64, 'MP4 bytes must be non-empty Uint8Array');
});

test('getH264CodecCandidates selects appropriate minimum H.264 level for 720p, 1080p, and 4K', () => {
  // 720p @ 25fps: 80x45 = 3600 macroblocks, 90000 mb/s -> starts at L3.1 ('1f')
  const c720 = getH264CodecCandidates(1280, 720, 25);
  assert.deepEqual(c720.slice(0, 4), [
    'avc1.42001f',
    'avc1.42e01f',
    'avc1.4d001f',
    'avc1.64001f',
  ]);
  assert.equal(c720.length, 20); // 5 levels * 4 profiles

  // 1080p @ 25fps: 120x68 = 8160 macroblocks, 204000 mb/s -> starts at L4.0 ('28')
  const c1080p25 = getH264CodecCandidates(1920, 1080, 25);
  assert.deepEqual(c1080p25.slice(0, 4), [
    'avc1.420028',
    'avc1.42e028',
    'avc1.4d0028',
    'avc1.640028',
  ]);
  assert.equal(c1080p25.length, 16);

  // 1080p @ 60fps: 8160 macroblocks, 489600 mb/s -> starts at L4.2 ('2a')
  const c1080p60 = getH264CodecCandidates(1920, 1080, 60);
  assert.deepEqual(c1080p60.slice(0, 4), [
    'avc1.42002a',
    'avc1.42e02a',
    'avc1.4d002a',
    'avc1.64002a',
  ]);

  // 4K @ 30fps: 240x135 = 32400 macroblocks, 972000 mb/s -> starts at L5.1 ('33')
  const c4k30 = getH264CodecCandidates(3840, 2160, 30);
  assert.deepEqual(c4k30.slice(0, 4), [
    'avc1.420033',
    'avc1.42e033',
    'avc1.4d0033',
    'avc1.640033',
  ]);
  assert.equal(c4k30.length, 8);

  // 4K @ 60fps: 1944000 mb/s -> starts at L5.2 ('34')
  const c4k60 = getH264CodecCandidates(3840, 2160, 60);
  assert.deepEqual(c4k60, [
    'avc1.420034',
    'avc1.42e034',
    'avc1.4d0034',
    'avc1.640034',
  ]);
});

test('computeVideoBitrate scales with resolution and framerate and clamps to [1.5M, 16M]', () => {
  assert.equal(computeVideoBitrate(320, 180, 25), 1_500_000);
  assert.equal(computeVideoBitrate(1280, 720, 25), Math.round(1280 * 720 * 25 * 0.14));
  assert.equal(computeVideoBitrate(1920, 1080, 25), Math.round(1920 * 1080 * 25 * 0.14));
  assert.equal(computeVideoBitrate(3840, 2160, 60), 16_000_000);
});

test('computeVideoExportLayout preserves native resolution, crops letterbox, and rounds odd dims (zero scratch area)', () => {
  // 1. Preserves 1280x720 native resolution with no 640px cap
  const hd = computeVideoExportLayout({
    srcWidth: 1280,
    srcHeight: 720,
    gameBounds: { x: 0, y: 0, width: 1280, height: 720 },
  });
  assert.deepEqual(hd, {
    crop: { x: 0, y: 0, width: 1280, height: 720 },
    targetWidth: 1280,
    targetHeight: 720,
  });

  // 2. Preserves 1920x1080 and crops out letterbox bars cleanly
  const fhdLetterboxed = computeVideoExportLayout({
    srcWidth: 1920,
    srcHeight: 1200,
    gameBounds: { x: 0, y: 60, width: 1920, height: 1080 },
  });
  assert.deepEqual(fhdLetterboxed, {
    crop: { x: 0, y: 60, width: 1920, height: 1080 },
    targetWidth: 1920,
    targetHeight: 1080,
  });

  // 3. Rounds odd dimensions cleanly up to even without stretching crop
  const odd = computeVideoExportLayout({
    srcWidth: 853,
    srcHeight: 481,
    gameBounds: { x: 0, y: 0, width: 853, height: 481 },
  });
  assert.deepEqual(odd, {
    crop: { x: 0, y: 0, width: 853, height: 481 },
    targetWidth: 854,
    targetHeight: 482,
  });
});

test('sliceDvrVideoTrackForWindow trims 60 FPS H.264 GOPs to leading keyframe, rebases timestamps, and remuxes cleanly', () => {
  const avcDescription = new Uint8Array([
    1, 0x42, 0xe0, 0x2a, 0xff, 0xe1, 0x00, 0x04, 0x67, 0x42, 0xe0, 0x2a, 0x01, 0x00, 0x02, 0x68, 0xce,
  ]);
  const cfg = {
    codec: 'avc1.42e02a',
    codedWidth: 1280,
    codedHeight: 720,
    description: avcDescription,
  };

  // Build 3 seconds (180 frames @ 60 FPS) across 6 GOPs (keyframe every 30 frames / 0.5s)
  const frameUs = 16_667;
  const chunks = [];
  for (let i = 0; i < 180; i++) {
    const isKey = i % 30 === 0;
    chunks.push({
      data: new Uint8Array([0x00, 0x00, 0x00, 0x04, isKey ? 0x65 : 0x41, i & 0xff, 0x11, 0x22]),
      type: isKey ? 'key' : 'delta',
      timestampUs: 10_000_000 + i * frameUs,
      durationUs: frameUs,
      decoderConfig: isKey ? cfg : undefined,
    });
  }

  // Request last 1.0s ending at frame 149 (index 149 -> ~2.48s into buffer)
  const sliced = sliceDvrVideoTrackForWindow(
    { width: 1280, height: 720, codec: 'avc1.42e02a', framerate: 60, chunks },
    149,
    1.0
  );

  assert.equal(sliced.chunks[0].type, 'key');
  assert.ok(sliced.chunks[0].decoderConfig, 'Leading chunk must carry decoderConfig for mp4-muxer');
  assert.equal(sliced.chunks[0].timestampUs, 0, 'Output timestamps must start at 0');
  assert.equal(sliced.effectiveFps, 60, `Expected 60 FPS, got ${sliced.effectiveFps}`);
  assert.ok(sliced.chunks.length >= 60 && sliced.chunks.length <= 90, `Expected 60..90 GOP-aligned frames, got ${sliced.chunks.length}`);
  assert.ok(Math.abs(sliced.startTimestampMs - (10_000_000 + 60 * frameUs) / 1000) < 510);

  // Verify direct zero-reencode remux produces valid fast-start MP4
  const mp4Bytes = muxEncodedSamplesToMp4({
    width: 1280,
    height: 720,
    framerate: 60,
    videoChunks: sliced.chunks,
  });
  const latin1 = Buffer.from(mp4Bytes).toString('latin1');
  assert.ok(latin1.includes('ftyp') && latin1.includes('moov') && latin1.includes('avc1'));

  // Regression: changing export length while paused on a full 120s buffer slices cleanly without losing older frames
  const fullChunks = [];
  for (let i = 0; i < 120 * 60; i++) {
    const isKey = i % 30 === 0;
    fullChunks.push({
      data: new Uint8Array([0x00, 0x00, 0x00, 0x04, isKey ? 0x65 : 0x41, i & 0xff, 0x11, 0x22]),
      type: isKey ? 'key' : 'delta',
      timestampUs: i * frameUs,
      durationUs: frameUs,
      decoderConfig: isKey ? cfg : undefined,
    });
  }
  const fullTrack = { width: 1280, height: 720, codec: 'avc1.42e02a', framerate: 60, chunks: fullChunks };
  const lastIdx = fullChunks.length - 1;
  const s10 = sliceDvrVideoTrackForWindow(fullTrack, lastIdx, 10);
  const s60 = sliceDvrVideoTrackForWindow(fullTrack, lastIdx, 60);
  const s120 = sliceDvrVideoTrackForWindow(fullTrack, lastIdx, 120);
  assert.ok(s10.durationSec >= 9.9 && s10.durationSec <= 10.6, `Expected ~10s clip, got ${s10.durationSec}s`);
  assert.ok(s60.durationSec >= 59.9 && s60.durationSec <= 60.6, `Expected ~60s clip, got ${s60.durationSec}s`);
  assert.ok(s120.durationSec >= 119.5 && s120.durationSec <= 120.5, `Expected ~120s clip, got ${s120.durationSec}s`);
});
