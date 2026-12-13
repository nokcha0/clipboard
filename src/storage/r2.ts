import type { VaultPayload, VaultRecord } from '../crypto.ts';
import { MAX_PART, PART_BYTES, type Tier } from '../transfer.ts';
import { openShare, sealShare, shareURL, unavailable, type ShareItem } from '../share.ts';
import type { StorageBilling, StorageStatus } from '../../worker/allowance.ts';
import type { ActivityEvent, ActivityKind } from '../activity.ts';

const origin = (import.meta.env.VITE_CLIPBOARD_API ?? '').trim().replace(/\/$/, '');

class ConflictError extends Error {
  name = 'ConflictError';
}

async function readParts(size: number, get: (index: number) => Promise<Response>): Promise<Blob> {
  const count = Math.ceil(size / PART_BYTES);
  if (count < 1 || count > MAX_PART + 1) throw new Error('Invalid attachment size.');
  const parts: BlobPart[] = [];
  for (let i = 0; i < count; i += 1) parts.push(await (await get(i)).blob());
  return new Blob(parts);
}

export function readShare(hash: string) {
  return openShare(hash, async (path, proof) => {
    const response = await fetch(`${origin}/api${path}`, {
      headers: { Authorization: `Share ${proof}` },
      cache: 'no-store',
      credentials: 'omit',
    });
    if (response.status === 404) throw unavailable();
    if (!response.ok) throw new Error('Could not load the shared item.');
    return response;
  }, readParts);
}

class SessionExpiredError extends Error {
  name = 'SessionExpired';
  constructor() {
    super('Unlock again to continue.');
  }
}

class CooldownError extends Error {
  name = 'Cooldown';
  readonly retryAfter: number;
  constructor(retryAfter: number) {
    super('Try again later.');
    this.retryAfter = retryAfter;
  }
}

interface Session {
  token: string;
  secret: string;
}

export interface ClipboardStore {
  unlock(pin: string): Promise<string>;
  lock(): void;
  load(): Promise<VaultRecord | null>;
  storageBilling(): Promise<StorageBilling>;
  storageStatus(): Promise<StorageStatus>;
  activity(kind: ActivityKind): Promise<ActivityEvent[]>;
  save(revision: number, payload: VaultPayload): Promise<void>;
  putAttachment(
    id: string, tier: Tier, blob: Blob, expiry: number, progress: (percent: number) => void,
  ): Promise<void>;
  getAttachment(id: string, tier: Tier, size: number): Promise<Blob>;
  deleteAttachment(id: string, tier: Tier): Promise<void>;
  createShare(item: ShareItem): Promise<string>;
}

export function createStore(): ClipboardStore {
  let token: string | undefined;

  function request(path: string, options: RequestInit = {}): Promise<Response> {
    const headers = new Headers(options.headers);
    if (token) headers.set('Authorization', `Bearer ${token}`);
    return fetch(`${origin}/api${path}`, { ...options, headers, cache: 'no-store', credentials: 'omit' });
  }

  function send(path: string, method: string, body: unknown): Promise<Response> {
    return request(path, {
      method,
      body: JSON.stringify(body),
      headers: { 'Content-Type': 'application/json' },
    });
  }

  async function check(response: Response): Promise<Response> {
    if (response.status === 409) throw new ConflictError();
    if (response.status === 401) throw new SessionExpiredError();
    if (response.status === 404) throw new Error('This item expired or was deleted.');
    if (!response.ok) throw new Error('Could not reach the clipboard. Try again.');
    return response;
  }

  const item = (tier: Tier, id: string): string => `/items/${tier}/${id}`;

  return {
    async unlock(pin: string): Promise<string> {
      const response = await send('/unlock', 'POST', { pin });
      if (response.status === 401) throw new Error('Incorrect PIN.');
      if (response.status === 429) {
        const { retryAfter } = await response.json() as { retryAfter: number };
        throw new CooldownError(retryAfter);
      }
      const session = await (await check(response)).json() as Session;
      token = session.token;
      return session.secret;
    },
    lock(): void {
      if (!token) return;
      void request('/logout', { method: 'POST', keepalive: true }).catch(() => {});
      token = undefined;
    },
    async load(): Promise<VaultRecord | null> {
      const response = await check(await request('/vault'));
      return await response.json() as VaultRecord | null;
    },
    async storageStatus(): Promise<StorageStatus> {
      const response = await check(await request('/storage-status'));
      return await response.json() as StorageStatus;
    },
    async storageBilling(): Promise<StorageBilling> {
      const response = await check(await request('/storage-status?summary=1'));
      return await response.json() as StorageBilling;
    },
    async activity(kind: ActivityKind): Promise<ActivityEvent[]> {
      return await (await check(await request(`/activity?kind=${kind}`))).json() as ActivityEvent[];
    },
    async save(revision: number, payload: VaultPayload): Promise<void> {
      await check(await send('/vault', 'PUT', { revision, payload }));
    },
    async putAttachment(
      id: string, tier: Tier, blob: Blob, expiry: number, progress: (percent: number) => void,
    ): Promise<void> {
      for (let start = 0, i = 0; start < blob.size; start += PART_BYTES, i += 1) {
        const end = Math.min(start + PART_BYTES, blob.size);
        const response = await request(`${item(tier, id)}/${i}?expires=${expiry}`, {
          method: 'PUT', body: blob.slice(start, end),
        });
        await check(response);
        progress(Math.round(100 * end / blob.size));
      }
    },
    getAttachment(id: string, tier: Tier, size: number): Promise<Blob> {
      return readParts(size, async (index) => check(await request(`${item(tier, id)}/${index}`)));
    },
    async deleteAttachment(id: string, tier: Tier): Promise<void> {
      await check(await request(item(tier, id), { method: 'DELETE' }));
    },
    async createShare(entry: ShareItem): Promise<string> {
      const { sealed, proof } = await sealShare(entry);
      await check(await send(`${item(entry.tier, entry.id)}/share`, 'PUT', { ...sealed, proof }));
      return shareURL(entry);
    },
  };
}
