import { DurableObject } from 'cloudflare:workers';
import { ActivityLog, type ActivityRecord } from './activity.ts';
import { PINLimits } from './pin-limits.ts';
import type { LoginOutcome } from '../src/activity.ts';
import type { ItemExpiry, Tier } from '../src/transfer.ts';
import { deleteItemBytes, FIRST_PART, REVOCATION, storedExpiry } from './item-storage.ts';

const encoder = new TextEncoder();
const AUTH = 'auth-v3';
const SESSION_MS = 60 * 60 * 1000;
const MAX_SESSIONS = 24;
const SESSION_TOKEN = /^[a-f0-9]{64}$/;
const IS_PIN = /^[0-9]{1,32}$/;
const INITIAL_PIN = /^[0-9]{6,32}$/;
const PIN_CONTEXT = 'web-clipboard/pin/v1';
const PIN_LIMIT_CONTEXT = 'web-clipboard/pin-network/v1';
const WRAP_CONTEXT = 'web-clipboard/pin-wrap/v1';
const WRAP_DATA = 'web-clipboard/pin-wrap-data/v1';
const RECOVERY = 'pin-recovery';
const PURGING = '~purging/';
const PURGED = '~purged/';
const SWEEP_CURSOR = '~sweep-cursor';

function hex(bytes: ArrayBuffer | Uint8Array): string {
  return [...new Uint8Array(bytes)].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

function base64(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...new Uint8Array(bytes)));
}

function fromBase64(value: string): Uint8Array {
  return Uint8Array.from(atob(value), (character) => character.charCodeAt(0));
}

function base64url(bytes: Uint8Array): string {
  return base64(bytes).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
}

interface Wrap {
  salt: string;
  iv: string;
  data: string;
}

interface Session {
  hash: string;
  expires: number;
}

interface GateState {
  verifier: ArrayBuffer;
  wrap?: Wrap;
  sessions: Session[];
}

export interface GateEnv {
  BUCKET: R2Bucket;
  CLIPBOARD_MASTER_KEY?: string;
  CLIPBOARD_INITIAL_PIN?: string;
}

export interface UnlockResult {
  status: number;
  outcome: LoginOutcome;
  token?: string;
  secret?: string;
  retryAfter?: number;
}

export class PINGate extends DurableObject<GateEnv> {
  private activity?: ActivityLog;
  private pinLimits?: PINLimits;
  private hmac: Promise<CryptoKey> | undefined;
  private hkdf: Promise<CryptoKey> | undefined;

  constructor(ctx: DurableObjectState, env: GateEnv) {
    super(ctx, env);
    this.hmac = undefined;
    this.hkdf = undefined;
  }

  private master(): Uint8Array {
    const secret = this.env.CLIPBOARD_MASTER_KEY;
    if (!secret || !/^[0-9a-f]{64}$/i.test(secret)) {
      throw new Error('Clipboard master key is missing.');
    }
    const pairs = secret.match(/../g);
    if (!pairs) throw new Error('Clipboard master key is missing.');
    return Uint8Array.from(pairs, (byte) => parseInt(byte, 16));
  }

  private key(): Promise<CryptoKey> {
    this.hmac ??= crypto.subtle.importKey(
      'raw', this.master(), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign', 'verify'],
    );
    return this.hmac;
  }

  private async wrapKey(salt: string): Promise<CryptoKey> {
    this.hkdf ??= crypto.subtle.importKey('raw', this.master(), 'HKDF', false, ['deriveKey']);
    return crypto.subtle.deriveKey(
      {
        name: 'HKDF',
        hash: 'SHA-256',
        salt: fromBase64(salt),
        info: encoder.encode(WRAP_CONTEXT),
      },
      await this.hkdf,
      { name: 'AES-GCM', length: 256 },
      false,
      ['encrypt', 'decrypt'],
    );
  }

  private async verifier(pin: string): Promise<ArrayBuffer> {
    return crypto.subtle.sign('HMAC', await this.key(), encoder.encode(`${PIN_CONTEXT}/${pin}`));
  }

  private async networkKey(network: string): Promise<string> {
    return hex(await crypto.subtle.sign('HMAC', await this.key(), encoder.encode(`${PIN_LIMIT_CONTEXT}/${network}`)));
  }

  private async sealContentKey(contentKey: Uint8Array, salt: string): Promise<Wrap> {
    const key = await this.wrapKey(salt);
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const data = await crypto.subtle.encrypt(
      { name: 'AES-GCM', iv, additionalData: encoder.encode(WRAP_DATA) },
      key,
      contentKey,
    );
    return { salt, iv: base64(iv), data: base64(new Uint8Array(data)) };
  }

  private async openContentKey(state: GateState): Promise<Uint8Array> {
    const wrap = state.wrap;
    if (!wrap?.salt || !wrap.iv || !wrap.data) {
      throw new Error('Clipboard key material is missing.');
    }
    const key = await this.wrapKey(wrap.salt);
    const contentKey = await crypto.subtle.decrypt(
      {
        name: 'AES-GCM',
        iv: fromBase64(wrap.iv),
        additionalData: encoder.encode(WRAP_DATA),
      },
      key,
      fromBase64(wrap.data),
    );
    return new Uint8Array(contentKey);
  }

  private async state(): Promise<GateState> {
    const saved = await this.ctx.storage.get<GateState>(AUTH);
    if (saved) return saved;
    const pin = this.env.CLIPBOARD_INITIAL_PIN;
    if (!pin || !INITIAL_PIN.test(pin)) throw new Error('Clipboard PIN is missing.');
    const verifier = await this.verifier(pin);
    const contentKey = crypto.getRandomValues(new Uint8Array(32));
    const wrap = await this.sealContentKey(
      contentKey, base64(crypto.getRandomValues(new Uint8Array(32))),
    );
    const state: GateState = { verifier, wrap, sessions: [] };
    await this.ctx.storage.put(AUTH, state);
    return state;
  }

  async unlock(pin: unknown, network: string): Promise<UnlockResult> {
    if (typeof pin !== 'string' || !IS_PIN.test(pin)) return { status: 401, outcome: 'invalid' };
    return this.ctx.blockConcurrencyWhile(async () => {
      const key = await this.key();
      const networkKey = await this.networkKey(network);
      const limits = this.pinLimits ??= new PINLimits(this.ctx.storage);
      const now = Date.now();
      const recovery = await this.ctx.storage.get<{ network: string; expires: number }>(RECOVERY);
      const reserved = recovery?.network === networkKey && recovery.expires > now;
      const attempt = limits.reserve(networkKey, now, reserved);
      if ('retryAfter' in attempt) return { status: 429, ...attempt };
      if (reserved) await this.ctx.storage.delete(RECOVERY);
      const state = await this.state();
      const valid = await crypto.subtle.verify(
        'HMAC', key, state.verifier, encoder.encode(`${PIN_CONTEXT}/${pin}`),
      );
      if (!valid) {
        const retryAfter = limits.fail(networkKey, attempt.failures, now);
        return { status: retryAfter ? 429 : 401, outcome: 'incorrect', retryAfter };
      }

      const contentKey = await this.openContentKey(state);
      const token = hex(crypto.getRandomValues(new Uint8Array(32)));
      state.sessions = state.sessions
        .filter(({ expires }) => expires > now)
        .slice(-(MAX_SESSIONS - 1));
      state.sessions.push({ hash: await this.hash(token), expires: now + SESSION_MS });
      await this.ctx.storage.put(AUTH, state);
      limits.clear(networkKey);
      return { status: 200, outcome: 'success', token, secret: `clip1_${base64url(contentKey)}` };
    });
  }

  async reserveRecovery(network: string): Promise<void> {
    await this.ctx.blockConcurrencyWhile(async () => {
      const networkKey = await this.networkKey(network);
      await this.ctx.storage.put(RECOVERY, { network: networkKey, expires: Date.now() + 120_000 });
    });
  }

  private activityLog(): ActivityLog {
    return this.activity ??= new ActivityLog(this.ctx.storage);
  }

  appendActivity(event: ActivityRecord): Promise<void> {
    return this.ctx.blockConcurrencyWhile(() => this.activityLog().append(event));
  }

  listActivity(): ActivityRecord[] {
    return this.activityLog().list();
  }

  async hashBrowserFingerprint(value: string): Promise<string> {
    return hex(await crypto.subtle.sign('HMAC', await this.key(), encoder.encode(`clipboard/browser-fingerprint/v1/${value}`)));
  }

  async itemExpiry(key: string): Promise<ItemExpiry | null> {
    return await this.ctx.storage.get<ItemExpiry>(key) ?? null;
  }

  async setItemExpiry(key: string, original: number, expiry: ItemExpiry): Promise<boolean> {
    return this.ctx.storage.transaction(async (storage) => {
      if (await storage.get(PURGING + key) || await storage.get(PURGED + key)) return false;
      const current = (await storage.get<ItemExpiry>(key))?.expires ?? original;
      if (current !== 0 && current <= Date.now()) return false;
      await storage.put(key, expiry);
      return true;
    });
  }

  async itemExpiries(): Promise<Record<string, ItemExpiry>> {
    return Object.fromEntries(await this.ctx.storage.list<ItemExpiry>({ end: '~' }));
  }

  async purgedItems(keys: string[]): Promise<string[]> {
    const found = await this.ctx.storage.get<boolean>(keys.map(key => PURGED + key));
    return keys.filter(key => found.has(PURGED + key));
  }

  async isBeingPurged(key: string): Promise<boolean> {
    return (await this.ctx.storage.get([PURGING + key, PURGED + key])).size > 0;
  }

  async finishItemDeletion(key: string, expired = false): Promise<void> {
    await this.ctx.storage.transaction(async (storage) => {
      await storage.put(PURGED + key, true);
      await storage.delete(PURGING + key);
      // A vault may still contain the previous deadline until it next saves.
      if (!expired) await storage.delete(key);
    });
  }

  private async claimExpiredItem(key: string, original: number): Promise<boolean> {
    return this.ctx.storage.transaction(async (storage) => {
      if (await storage.get(PURGED + key)) return false;
      const expires = (await storage.get<ItemExpiry>(key))?.expires ?? original;
      if (expires === 0 || expires > Date.now()) return false;
      await storage.put(PURGING + key, true);
      return true;
    });
  }

  private async purgeItem(key: string): Promise<void> {
    const prefix = `uploads/${key}/`;
    await this.env.BUCKET.put(prefix + REVOCATION, '');
    await deleteItemBytes(this.env.BUCKET, prefix);
    await this.finishItemDeletion(key, true);
  }

  async sweepExpiredItems(): Promise<void> {
    const pending = await this.ctx.storage.list<boolean>({ prefix: PURGING, limit: 64 });
    const cursor = await this.ctx.storage.get<string>(SWEEP_CURSOR);
    const page = await this.env.BUCKET.list({ prefix: 'uploads/', cursor, limit: 128, include: ['customMetadata'] });
    const retry = new Set([...pending.keys()].map(key => key.slice(PURGING.length)));
    for (const object of page.objects) {
      const match = object.key.match(FIRST_PART);
      if (!match) continue;
      const [, key, tier] = match;
      const original = storedExpiry(object, tier as Tier);
      if (original !== undefined && await this.claimExpiredItem(key, original)) retry.add(key);
    }
    for (const key of retry) {
      try {
        await this.purgeItem(key);
      } catch {
        console.error('Could not finish expired Clipboard storage cleanup; will retry.');
      }
    }
    if (page.truncated) await this.ctx.storage.put(SWEEP_CURSOR, page.cursor);
    else await this.ctx.storage.delete(SWEEP_CURSOR);
  }

  async alarm(): Promise<void> {
    await this.ctx.blockConcurrencyWhile(() => this.activityLog().purge());
  }

  private async hash(token: string): Promise<string> {
    return hex(await crypto.subtle.digest('SHA-256', encoder.encode(token)));
  }

  async authorize(token: string): Promise<boolean> {
    if (!SESSION_TOKEN.test(token)) return false;
    const hash = await this.hash(token);
    const state = await this.ctx.storage.get<GateState>(AUTH);
    return state?.sessions.some((session) => session.hash === hash && session.expires > Date.now()) ?? false;
  }

  async logout(token: string): Promise<void> {
    await this.ctx.blockConcurrencyWhile(async () => {
      const state = await this.ctx.storage.get<GateState>(AUTH);
      if (!state || !SESSION_TOKEN.test(token)) return;
      const hash = await this.hash(token);
      state.sessions = state.sessions.filter((session) => session.hash !== hash);
      await this.ctx.storage.put(AUTH, state);
    });
  }
}
