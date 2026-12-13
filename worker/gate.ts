import { DurableObject } from 'cloudflare:workers';
import { ActivityLog } from './activity.ts';
import type { ActivityEvent, LoginOutcome } from '../src/activity.ts';

const encoder = new TextEncoder();
const AUTH = 'auth-v3';
const SESSION_MS = 60 * 60 * 1000;
const MAX_SESSIONS = 24;
const SESSION_TOKEN = /^[a-f0-9]{64}$/;
const IS_PIN = /^[0-9]{1,32}$/;
const INITIAL_PIN = /^[0-9]{6,32}$/;
const PIN_CONTEXT = 'web-clipboard/pin/v1';
const WRAP_CONTEXT = 'web-clipboard/pin-wrap/v1';
const WRAP_DATA = 'web-clipboard/pin-wrap-data/v1';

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
  failures: number;
  until: number;
  sessions: Session[];
}

export interface GateEnv {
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
    const state: GateState = { verifier, wrap, failures: 0, until: 0, sessions: [] };
    await this.ctx.storage.put(AUTH, state);
    return state;
  }

  async unlock(pin: unknown): Promise<UnlockResult> {
    if (typeof pin !== 'string' || !IS_PIN.test(pin)) return { status: 401, outcome: 'invalid' };
    return this.ctx.blockConcurrencyWhile(async () => {
      const state = await this.state();
      const now = Date.now();
      if (state.until > now) {
        return { status: 429, outcome: 'locked', retryAfter: Math.ceil((state.until - now) / 1000) };
      }
      const valid = await crypto.subtle.verify(
        'HMAC', await this.key(), state.verifier, encoder.encode(`${PIN_CONTEXT}/${pin}`),
      );
      if (!valid) {
        state.failures += 1;
        const retryAfter = state.failures < 2
          ? 0
          : Math.min(900, 30 * 2 ** Math.min(5, state.failures - 2));
        state.until = now + retryAfter * 1000;
        await this.ctx.storage.put(AUTH, state);
        return { status: retryAfter ? 429 : 401, outcome: 'incorrect', retryAfter };
      }

      const contentKey = await this.openContentKey(state);
      const token = hex(crypto.getRandomValues(new Uint8Array(32)));
      state.sessions = state.sessions
        .filter(({ expires }) => expires > now)
        .slice(-(MAX_SESSIONS - 1));
      state.sessions.push({ hash: await this.hash(token), expires: now + SESSION_MS });
      state.failures = 0;
      state.until = 0;
      await this.ctx.storage.put(AUTH, state);
      return { status: 200, outcome: 'success', token, secret: `clip1_${base64url(contentKey)}` };
    });
  }

  private activityLog(): ActivityLog {
    return this.activity ??= new ActivityLog(this.ctx.storage);
  }

  appendActivity(event: ActivityEvent): Promise<void> {
    return this.ctx.blockConcurrencyWhile(() => this.activityLog().append(event));
  }

  listActivity(): ActivityEvent[] {
    return this.activityLog().list();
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
