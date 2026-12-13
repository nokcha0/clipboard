import assert from 'node:assert/strict';
import { test } from 'node:test';
import { activityDevice } from '../worker/activity-device.ts';

test('recognizes common operating systems and device types without guessing from an empty agent', () => {
  const headers = new Headers();
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (iPad; CPU OS 18_4) Mobile Safari'), { os: 'iPadOS', deviceType: 'tablet' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Mobile/15E148 Safari'), { os: 'iPadOS', deviceType: 'tablet' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_4) Mobile Safari'), { os: 'iOS', deviceType: 'phone' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (Linux; Android 14; K) Chrome/145.0 Mobile Safari'), { os: 'Android', deviceType: 'phone' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (Linux; Android 14; K) Chrome/145.0 Safari'), { os: 'Android', deviceType: 'tablet' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (Linux; Android 14; Android TV)'), { os: 'Android' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'), { os: 'Windows', deviceType: 'desktop' });
  assert.deepEqual(activityDevice(headers, 'Mozilla/5.0 (X11; CrOS x86_64 14541.0.0)'), { os: 'ChromeOS', deviceType: 'desktop' });
  assert.deepEqual(activityDevice(headers, ''), {});
});

test('uses platform and mobile hints when the user agent omits them', () => {
  const headers = new Headers({
    'Sec-CH-UA-Platform': '"Android"',
    'Sec-CH-UA-Mobile': '?1',
  });
  assert.deepEqual(activityDevice(headers, ''), { os: 'Android', deviceType: 'phone' });
  assert.deepEqual(activityDevice(new Headers({ 'Sec-CH-UA-Platform': '"iOS"' }), ''), { os: 'iOS' });
});
