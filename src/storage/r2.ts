import type { VaultPayload, VaultRecord } from '../crypto.ts';
import type { ItemExpiry, Tier } from '../transfer.ts';
import { readAttachment, type AttachmentDescriptor } from '../attachments.ts';
import { openShare, sealShare, unavailable, type ShareItem } from '../share.ts';
import type { StorageBilling, StorageStatus } from '../../worker/allowance.ts';
import type { ActivityEvent } from '../activity.ts';

const origin = (import.meta.env.VITE_CLIPBOARD_API ?? '').trim().replace(/\/$/, '');

class ConflictError extends Error {
  name = 'ConflictError';
}

export function readShare(identity: Parameters<typeof openShare>[0]) {
  return openShare(identity, async (path, proof) => {
    const response = await fetch(`${origin}/api${path}`, {
      headers: { Authorization: `Share ${proof}` },
      cache: 'no-store',
      credentials: 'omit',
    });
    if (response.status === 404) throw unavailable();
    if (!response.ok) throw new Error('Could not load the shared item.');
    return response;
  });
}

class SessionExpiredError extends Error {
  name = 'SessionExpired';
  constructor() {
    super('Unlock again to continue.');
  }
}

function retryMessage(seconds: number): string {
  if (!Number.isSafeInteger(seconds) || seconds < 1) return 'Try again later.';
  const wait = seconds < 60 ? `${seconds}s` : `${Math.ceil(seconds / 60)} min`;
  return `Try again in ${wait}.`;
}

interface Session {
  token: string;
  secret: string;
}

export interface ClipboardStore {
  unlock(pin: string, deviceId: string, fingerprint: string): Promise<string>;
  lock(): void;
  load(): Promise<VaultRecord | null>;
  storageBilling(): Promise<StorageBilling>;
  storageStatus(): Promise<StorageStatus>;
  activity(linkId: string, deviceId: string): Promise<ActivityEvent[]>;
  save(revision: number, payload: VaultPayload): Promise<void>;
  purgedItems(keys: string[]): Promise<string[]>;
  putAttachment(
    id: string, tier: Tier, parts: AsyncIterable<Blob>, size: number, expiry: number, progress: (percent: number) => void,
  ): Promise<void>;
  getAttachment(tier: Tier, attachment: AttachmentDescriptor, onPart: () => void): Promise<Blob>;
  changeExpiry(id: string, tier: Tier, next: Tier): Promise<ItemExpiry>;
  deleteAttachment(id: string, tier: Tier): Promise<void>;
  revokeShare(id: string, tier: Tier): Promise<void>;
  createShare(item: ShareItem): Promise<void>;
}

export function createStore(): ClipboardStore {
  let token: string | undefined;
  let transfers = new AbortController();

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
    if (response.status === 413) throw new Error('Upload limit: 256 MiB total.');
    if (!response.ok) throw new Error('Could not reach the clipboard. Try again.');
    return response;
  }

  const item = (tier: Tier, id: string): string => `/items/${tier}/${id}`;

  return {
    async unlock(pin: string, deviceId: string, fingerprint: string): Promise<string> {
      const response = await send('/unlock', 'POST', { pin, deviceId, fingerprint });
      if (response.status === 401) throw new Error('Incorrect PIN.');
      if (response.status === 429) {
        const { retryAfter } = await response.json() as { retryAfter: number };
        throw new Error(retryMessage(retryAfter));
      }
      const session = await (await check(response)).json() as Session;
      token = session.token;
      return session.secret;
    },
    lock(): void {
      transfers.abort();
      transfers = new AbortController();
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
    async activity(linkId: string, deviceId: string): Promise<ActivityEvent[]> {
      const response = linkId
        ? await request(`/activity?kind=shares&link=${encodeURIComponent(linkId)}`)
        : await request('/activity?kind=logins', { headers: { 'X-Clipboard-Device': deviceId } });
      return await (await check(response)).json() as ActivityEvent[];
    },
    async save(revision: number, payload: VaultPayload): Promise<void> {
      await check(await send('/vault', 'PUT', { revision, payload }));
    },
    async purgedItems(keys: string[]): Promise<string[]> {
      return (await check(await send('/vault', 'POST', keys))).json();
    },
    async putAttachment(
      id: string, tier: Tier, parts: AsyncIterable<Blob>, size: number, expiry: number, progress: (percent: number) => void,
    ): Promise<void> {
      let index = 0;
      let uploaded = 0;
      const { signal } = transfers;
      for await (const part of parts) {
        signal.throwIfAborted();
        const response = await request(`${item(tier, id)}/${index}?expires=${expiry}`, {
          method: 'PUT', body: part, signal,
        });
        await check(response);
        index += 1;
        uploaded += part.size;
        progress(Math.floor(100 * uploaded / size));
      }
      if (uploaded !== size) throw new Error('The upload was incomplete. Try again.');
    },
    getAttachment(tier: Tier, attachment: AttachmentDescriptor, onPart: () => void): Promise<Blob> {
      const { signal } = transfers;
      return readAttachment(attachment, async (index) => {
        signal.throwIfAborted();
        return check(await request(`${item(tier, attachment.id)}/${index}`, { signal }));
      }, onPart);
    },
    async changeExpiry(id: string, tier: Tier, next: Tier): Promise<ItemExpiry> {
      return (await check(await send(`${item(tier, id)}/expiry`, 'PUT', { tier: next }))).json();
    },
    async deleteAttachment(id: string, tier: Tier): Promise<void> {
      await check(await request(item(tier, id), { method: 'DELETE' }));
    },
    async revokeShare(id: string, tier: Tier): Promise<void> {
      const response = await request(`${item(tier, id)}/share`, { method: 'DELETE' });
      if (response.status === 404 || response.status === 405) {
        throw new Error('Update the Clipboard Worker before deleting this item.');
      }
      await check(response);
    },
    async createShare(entry: ShareItem): Promise<void> {
      const { sealed, proof } = await sealShare(entry);
      await check(await send(`${item(entry.tier, entry.id)}/share`, 'PUT', { ...sealed, proof }));
    },
  };
}
