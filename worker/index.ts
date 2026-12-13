import { ITEM_ID_PATTERN, MAX_ENCRYPTED_ATTACHMENT_BYTES, MAX_PART, PART_BYTES, RETENTION_DAYS, TIER_PATTERN, type Tier } from '../src/transfer.ts';
import { PINGate, type GateEnv } from './gate.ts';
import { loadStorageBilling, loadStorageStatus, type BillingEnv } from './allowance.ts';
import { activityVisit, type ActivityRecord } from './activity.ts';
import { pinNetwork } from './pin-limits.ts';
import type { ActivityKind, LoginOutcome } from '../src/activity.ts';
import { deleteItemBytes, EXPIRY_KEY, REVOCATION, SHARE_RECORD, storedExpiry } from './item-storage.ts';

export { PINGate };

const INDEX = 'vault/index.json';
const MAX_INDEX_BYTES = 4_200_000;
const PART_PATH = new RegExp(`^/api/items/${TIER_PATTERN}/${ITEM_ID_PATTERN}(?:/([0-9]{1,3}|share|expiry))?$`);
const SHARE_PATH = new RegExp(`^/api/share/${TIER_PATTERN}/${ITEM_ID_PATTERN}(?:/([0-9]{1,3}))?$`);
const SHARE_PROOF = /^[a-f0-9]{64}$/;
const ACTIVITY_ID = new RegExp(`^${ITEM_ID_PATTERN}$`);
const DEVICE_HEADER = 'X-Clipboard-Device';
const BROWSER_FINGERPRINT = /^[a-f0-9]{32}$/;

interface Env extends GateEnv, BillingEnv {
  PIN_GATE: DurableObjectNamespace<PINGate>;
  CLIPBOARD_ORIGIN?: string;
  CLIPBOARD_RECOVERY_KEY?: string;
}

interface VaultPayload {
  version: 1;
  salt: string;
  iv: string;
  ciphertext: string;
}

type BodyPart = ArrayBuffer | ArrayBufferView | string | Blob;

class RequestError extends Error {
  readonly status: number;
  constructor(status: number) {
    super();
    this.status = status;
  }
}

// Bound untrusted requests even when no Content-Length is available.
async function boundedBody(request: Request, limit: number): Promise<Blob> {
  if (!request.body || Number(request.headers.get('Content-Length')) > limit) {
    throw new RequestError(413);
  }
  const reader = request.body.getReader();
  const parts: BodyPart[] = [];
  let size = 0;
  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) return new Blob(parts);
      const chunk = value;
      if (!chunk) continue;
      size += chunk.length;
      if (size > limit) {
        await reader.cancel();
        throw new RequestError(413);
      }
      parts.push(chunk);
    }
  } finally {
    reader.releaseLock();
  }
}

async function jsonBody(request: Request, limit: number): Promise<unknown> {
  const body = await boundedBody(request, limit);
  try {
    return JSON.parse(await body.text()) as unknown;
  } catch {
    throw new RequestError(400);
  }
}

async function index(request: Request, bucket: R2Bucket, expiries: DurableObjectStub<PINGate>): Promise<Response> {
  if (request.method === 'GET') {
    const object = await bucket.get(INDEX);
    if (!object) return Response.json(null);
    const changed = await expiries.itemExpiries();
    if (Object.keys(changed).length === 0) {
      return new Response(object.body, { headers: { 'Content-Type': 'application/json' } });
    }
    return Response.json({ ...await object.json<{ revision: number; payload: VaultPayload }>(), expiries: changed });
  }
  if (request.method === 'POST') {
    const keys = await jsonBody(request, 8192);
    if (!Array.isArray(keys) || keys.length === 0 || keys.length > 128 ||
        keys.some(key => typeof key !== 'string' || !EXPIRY_KEY.test(key))) throw new RequestError(400);
    return Response.json(await expiries.purgedItems(keys as string[]));
  }
  if (request.method !== 'PUT') return new Response(null, { status: 405 });

  const parsed = (await jsonBody(request, MAX_INDEX_BYTES) ?? {}) as {
    revision?: unknown;
    payload?: unknown;
  };
  const revision = parsed.revision;
  const candidate = parsed.payload;
  if (typeof revision !== 'number' || !Number.isSafeInteger(revision) || revision < 0
      || !candidate || typeof candidate !== 'object') {
    throw new RequestError(400);
  }
  const record = candidate as Partial<VaultPayload>;
  if (record.version !== 1
      || typeof record.salt !== 'string' || !/^[A-Za-z0-9+/]{43}=$/.test(record.salt)
      || typeof record.iv !== 'string' || !/^[A-Za-z0-9+/]{16}$/.test(record.iv)
      || typeof record.ciphertext !== 'string') {
    throw new RequestError(400);
  }
  const payload: VaultPayload = {
    version: 1, salt: record.salt, iv: record.iv, ciphertext: record.ciphertext,
  };
  const object = await bucket.head(INDEX);
  if (Number(object?.customMetadata?.revision ?? 0) !== revision) {
    return new Response(null, { status: 409 });
  }
  const next = revision + 1;
  const result = await bucket.put(INDEX, JSON.stringify({ revision: next, payload }), {
    onlyIf: object ? new Headers({ 'If-Match': object.httpEtag }) : new Headers({ 'If-None-Match': '*' }),
    customMetadata: { revision: String(next) },
  });
  return new Response(null, { status: result ? 204 : 409 });
}

function allowedExpiry(expires: number | undefined): expires is number {
  return expires === 0 || (expires !== undefined && expires > Date.now());
}

function validPart(part: string): boolean {
  return Number(part) <= MAX_PART && String(Number(part)) === part;
}

async function attachment(bucket: R2Bucket, key: string, tier: Tier, expires?: number): Promise<Response> {
  const object = await bucket.get(key);
  if (!object) return new Response(null, { status: 404 });
  if (!allowedExpiry(expires ?? storedExpiry(object, tier))) {
    await object.body.cancel();
    return new Response(null, { status: 404 });
  }
  return new Response(object.body, { headers: { 'Content-Type': 'application/octet-stream' } });
}

async function sha256Hex(value: string): Promise<string> {
  const hash = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(value));
  return Array.from(new Uint8Array(hash), (byte) => byte.toString(16).padStart(2, '0')).join('');
}

async function createShare(request: Request, bucket: R2Bucket, prefix: string, tier: Tier, expires?: number): Promise<Response> {
  const parsed = (await jsonBody(request, 4096) ?? {}) as { iv?: unknown; ciphertext?: unknown; proof?: unknown };
  const { iv, ciphertext, proof } = parsed;
  if (typeof iv !== 'string' || !/^[A-Za-z0-9+/]{16}$/.test(iv)
      || typeof ciphertext !== 'string' || !/^[A-Za-z0-9+/]+={0,2}$/.test(ciphertext)
      || typeof proof !== 'string' || !SHARE_PROOF.test(proof)) throw new RequestError(400);
  const first = await bucket.head(prefix + '0');
  expires ??= storedExpiry(first, tier);
  if (!first || !allowedExpiry(expires) || await bucket.head(prefix + REVOCATION)) return new Response(null, { status: 404 });
  await bucket.put(prefix + SHARE_RECORD, JSON.stringify({ iv, ciphertext, expires }), {
    customMetadata: { expires: String(expires), proofHash: await sha256Hex(proof) },
  });
  // A concurrent revocation takes precedence even if the share record was written last.
  if (await bucket.head(prefix + REVOCATION)) {
    await bucket.delete(prefix + SHARE_RECORD);
    return new Response(null, { status: 404 });
  }
  return new Response(null, { status: 204 });
}

async function publicShare(request: Request, bucket: R2Bucket, match: RegExpMatchArray, expiries: DurableObjectStub<PINGate>): Promise<Response> {
  if (request.method !== 'GET') return new Response(null, { status: 405 });
  const proof = request.headers.get('Authorization')?.match(/^Share ([a-f0-9]{64})$/)?.[1];
  const [, tierValue, id, part] = match;
  if (!proof || (part !== undefined && !validPart(part))) return new Response(null, { status: 404 });
  const tier = tierValue as Tier;
  const prefix = `uploads/${tier}/${id}/`;
  const digest = await sha256Hex(proof);
  const record = await bucket.head(prefix + SHARE_RECORD);
  if (record?.customMetadata?.proofHash !== digest) return new Response(null, { status: 404 });
  const changed = await expiries.itemExpiry(`${tier}/${id}`);
  const expires = changed?.expires ?? storedExpiry(record, tier);
  if (!allowedExpiry(expires)) return new Response(null, { status: 404 });
  // Public metadata and parts follow the same availability rule.
  const first = await bucket.head(prefix + '0');
  if (!first || !allowedExpiry(changed?.expires ?? storedExpiry(first, tier))) {
    return new Response(null, { status: 404 });
  }
  if (part !== undefined) {
    const response = await attachment(bucket, prefix + part, tier, changed?.expires);
    if (response.ok && await bucket.head(prefix + REVOCATION)) {
      await response.body?.cancel();
      return new Response(null, { status: 404 });
    }
    return response;
  }
  const descriptor = await bucket.get(prefix + SHARE_RECORD);
  if (descriptor?.customMetadata?.proofHash !== digest) {
    await descriptor?.body.cancel();
    return new Response(null, { status: 404 });
  }
  const { iv, ciphertext } = await descriptor.json<{ iv: string; ciphertext: string }>();
  if (!allowedExpiry(expires) || await bucket.head(prefix + REVOCATION)) return new Response(null, { status: 404 });
  return Response.json({ iv, ciphertext, expires });
}

async function item(
  request: Request, bucket: R2Bucket, url: URL, match: RegExpMatchArray, expiries: DurableObjectStub<PINGate>,
): Promise<Response> {
  const [, tierValue, id, part] = match;
  const tier = tierValue as Tier;
  const expiryKey = `${tier}/${id}`;
  const prefix = `uploads/${tier}/${id}/`;
  if (request.method === 'DELETE' && part === 'share') {
    await bucket.put(prefix + REVOCATION, '');
    return new Response(null, { status: 204 });
  }
  if (request.method === 'DELETE' && part === undefined) {
    await bucket.put(prefix + REVOCATION, '');
    await deleteItemBytes(bucket, prefix);
    await expiries.finishItemDeletion(expiryKey);
    return new Response(null, { status: 204 });
  }
  if (request.method === 'PUT' && part === 'expiry') {
    const { tier: next } = (await jsonBody(request, 256) ?? {}) as { tier?: unknown };
    if (next !== '1d' && next !== '7d' && next !== '30d' && next !== 'never') throw new RequestError(400);
    const original = storedExpiry(await bucket.head(prefix + '0'), tier);
    if (original === undefined || await bucket.head(prefix + REVOCATION)) return new Response(null, { status: 404 });
    const expires = next === 'never' ? 0 : Date.now() + RETENTION_DAYS[next] * 86_400_000;
    if (!await expiries.setItemExpiry(expiryKey, original, { tier: next, expires })
        || await bucket.head(prefix + REVOCATION)) return new Response(null, { status: 404 });
    return Response.json({ tier: next, expires });
  }
  if (request.method === 'PUT' && part === 'share') {
    const expiry = await expiries.itemExpiry(expiryKey);
    return createShare(request, bucket, prefix, tier, expiry?.expires);
  }
  if (part === undefined || !validPart(part)) {
    return new Response(null, { status: 404 });
  }
  const key = prefix + part;
  if (request.method === 'GET') {
    const expiry = await expiries.itemExpiry(expiryKey);
    const response = await attachment(bucket, key, tier, expiry?.expires);
    // The marker also precedes removal of a shortened expiry override.
    if (response.ok && await bucket.head(prefix + REVOCATION) && await expiries.isBeingPurged(expiryKey)) {
      await response.body?.cancel();
      return new Response(null, { status: 404 });
    }
    return response;
  }
  if (request.method !== 'PUT') return new Response(null, { status: 405 });
  const upperBound = Math.min(PART_BYTES, MAX_ENCRYPTED_ATTACHMENT_BYTES - Number(part) * PART_BYTES);
  if (upperBound <= 0) throw new RequestError(413);
  const now = Date.now();
  const expiryParam = url.searchParams.get('expires');
  const requested = Number(expiryParam);
  let expires = 0;
  if (tier === 'never') {
    if (expiryParam !== '0') throw new RequestError(400);
  } else {
    if (!Number.isSafeInteger(requested) || requested <= now) throw new RequestError(400);
    expires = Math.min(requested, now + RETENTION_DAYS[tier] * 86_400_000);
  }
  const body = await boundedBody(request, upperBound);
  if (body.size === 0) throw new RequestError(400);
  if (await bucket.head(prefix + REVOCATION)) return new Response(null, { status: 404 });
  await bucket.put(key, body, { customMetadata: { expires: String(expires) } });
  if (await bucket.head(prefix + REVOCATION)) {
    await bucket.delete(key);
    return new Response(null, { status: 404 });
  }
  return new Response(null, { status: 204 });
}

function recordActivity(ctx: ExecutionContext, env: Env, kind: ActivityKind, event: ActivityRecord | Promise<ActivityRecord>): void {
  ctx.waitUntil(Promise.resolve(event).then(record => env.PIN_GATE.getByName(`activity:${kind}`).appendActivity(record)).catch(() => {
    console.error(`Could not record Clipboard ${kind} activity.`);
  }));
}

async function deviceFingerprint(id: unknown): Promise<string | undefined> {
  return typeof id === 'string' && ACTIVITY_ID.test(id) ? sha256Hex(`clipboard/device/v1/${id}`) : undefined;
}

async function route(request: Request, env: Env, url: URL, ctx: ExecutionContext): Promise<Response> {
  const expiries = env.PIN_GATE.getByName('item-expiries');
  const share = url.pathname.match(SHARE_PATH);
  if (share) {
    const response = await publicShare(request, env.BUCKET, share, expiries);
    // Count the authorized metadata open once, never the attachment chunks.
    if (response.ok && share[3] === undefined) {
      recordActivity(ctx, env, 'shares', { time: Date.now(), item: share[2], ...activityVisit(request, 'shares') });
    }
    return response;
  }
  const gate = env.PIN_GATE.getByName('web-clipboard');
  if (url.pathname === '/api/recovery' && request.method === 'POST') {
    const key = env.CLIPBOARD_RECOVERY_KEY;
    if (!key || !SHARE_PROOF.test(key)) return new Response(null, { status: 404 });
    const supplied = request.headers.get('Authorization')?.match(/^Bearer ([a-f0-9]{64})$/)?.[1];
    const encoder = new TextEncoder();
    if (!supplied || !crypto.subtle.timingSafeEqual(encoder.encode(supplied), encoder.encode(key))) {
      return new Response(null, { status: 401 });
    }
    const network = pinNetwork(request.headers.get('CF-Connecting-IP'));
    if (network === 'unknown') return new Response(null, { status: 400 });
    await gate.reserveRecovery(network);
    return new Response(null, { status: 204 });
  }
  if (url.pathname === '/api/unlock' && request.method === 'POST') {
    let outcome: LoginOutcome = 'error';
    const time = Date.now();
    let deviceHash: string | undefined;
    let browserFingerprint: string | undefined;
    try {
      const { pin, deviceId, fingerprint } = (await jsonBody(request, 256) ?? {}) as { pin?: unknown; deviceId?: unknown; fingerprint?: unknown };
      deviceHash = await deviceFingerprint(deviceId);
      if (typeof fingerprint === 'string' && BROWSER_FINGERPRINT.test(fingerprint)) {
        browserFingerprint = fingerprint;
      }
      // Take the edge's client address only; never accept a forwarded address from the caller.
      const network = pinNetwork(request.headers.get('CF-Connecting-IP'));
      const { status, outcome: result, ...body } = await gate.unlock(pin, network);
      outcome = result;
      const headers = status === 429 ? { 'Retry-After': String(body.retryAfter) } : undefined;
      return Response.json(body, { status, headers });
    } catch (error) {
      if (error instanceof RequestError) outcome = 'invalid';
      throw error;
    } finally {
      const visit = { time, outcome, deviceHash, ...activityVisit(request, 'logins') };
      const event = browserFingerprint
        ? gate.hashBrowserFingerprint(browserFingerprint).then(fingerprintHash => ({ ...visit, fingerprintHash }), () => visit)
        : visit;
      recordActivity(ctx, env, 'logins', event);
    }
  }

  const token = request.headers.get('Authorization')?.match(/^Bearer ([a-f0-9]{64})$/)?.[1];
  if (!token || !await gate.authorize(token)) return new Response(null, { status: 401 });
  if (url.pathname === '/api/logout' && request.method === 'POST') {
    await gate.logout(token);
    return new Response(null, { status: 204 });
  }
  if (url.pathname === '/api/vault') return index(request, env.BUCKET, expiries);
  if (url.pathname === '/api/activity' && request.method === 'GET') {
    const kind = url.searchParams.get('kind');
    if (kind === 'shares') {
      const link = url.searchParams.get('link');
      if (!link || !ACTIVITY_ID.test(link)) throw new RequestError(400);
      const events = await env.PIN_GATE.getByName('activity:shares').listActivity();
      return Response.json(events.filter(event => event.item === link));
    }
    if (kind === 'logins') {
      const [events, currentDevice] = await Promise.all([
        env.PIN_GATE.getByName('activity:logins').listActivity(),
        deviceFingerprint(request.headers.get(DEVICE_HEADER)),
      ]);
      return Response.json(events.map(({ deviceHash, fingerprintHash, ...event }) => ({
        ...event,
        thisDevice: currentDevice && deviceHash ? currentDevice === deviceHash : null,
        deviceGroup: deviceHash?.slice(0, 12) ?? null,
        fingerprintGroup: fingerprintHash?.slice(0, 12) ?? null,
      })));
    }
    throw new RequestError(400);
  }
  if (url.pathname === '/api/storage-status' && request.method === 'GET') {
    if (url.searchParams.get('summary') === '1') return Response.json(await loadStorageBilling(env));
    return Response.json(await loadStorageStatus(env, env.BUCKET));
  }
  const match = url.pathname.match(PART_PATH);
  if (match) return item(request, env.BUCKET, url, match, expiries);
  return new Response(null, { status: 404 });
}

export default {
  async scheduled(_controller: ScheduledController, env: Env): Promise<void> {
    await env.PIN_GATE.getByName('item-expiries').sweepExpiredItems();
  },
  async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    const url = new URL(request.url);
    if (!url.pathname.startsWith('/api/')) return new Response(null, { status: 404 });
    const origin = request.headers.get('Origin');
    const allowed = (env.CLIPBOARD_ORIGIN ?? '')
      .split(',')
      .map((value) => value.trim().replace(/\/$/, ''))
      .filter(Boolean);
    if (origin && origin !== url.origin && !allowed.includes(origin)) {
      return new Response(null, { status: 403, headers: { 'Cache-Control': 'no-store' } });
    }
    let response: Response;
    try {
      response = request.method === 'OPTIONS'
        ? new Response(null, { status: 204 })
        : await route(request, env, url, ctx);
    } catch (error) {
      response = new Response(null, { status: error instanceof RequestError ? error.status : 500 });
    }
    response.headers.set('Cache-Control', 'no-store');
    response.headers.set('X-Content-Type-Options', 'nosniff');
    response.headers.set('Vary', 'Origin');
    if (origin) {
      response.headers.set('Access-Control-Allow-Origin', origin);
      response.headers.set('Access-Control-Allow-Methods', 'GET, PUT, POST, DELETE, OPTIONS');
      response.headers.set('Access-Control-Allow-Headers', `Authorization, Content-Type, ${DEVICE_HEADER}`);
    }
    return response;
  },
} satisfies ExportedHandler<Env>;
