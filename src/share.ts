import { fromBase64, toBase64 } from './crypto.ts';
import { encryptedSize, openAttachment, type AttachmentDescriptor } from './attachments.ts';
import { ITEM_ID_PATTERN, TIER_PATTERN, type Tier } from './transfer.ts';

export interface ShareItem extends AttachmentDescriptor {
  tier: Tier;
  title: string;
  type: 'text' | 'file';
  mime?: string;
}

interface ShareIdentity {
  id: string;
  tier: Tier;
  assetKey: string;
}

interface SealedShare {
  iv: string;
  ciphertext: string;
}

type PublicRequest = (path: string, proof: string) => Promise<Response>;
type ReadParts = (size: number, get: (index: number) => Promise<Response>) => Promise<Blob>;
const encoder = new TextEncoder();
const decoder = new TextDecoder('utf-8', { fatal: true });
const linkPattern = new RegExp(`^#${TIER_PATTERN}\\.${ITEM_ID_PATTERN}\\.([A-Za-z0-9_-]{43})$`);

async function credentials({ id, tier, assetKey }: ShareIdentity) {
  const raw = fromBase64(assetKey);
  if (raw.length !== 32) throw new Error('Invalid share link.');
  const context = `web-clipboard/share/v1/${tier}/${id}`;
  const material = await crypto.subtle.importKey('raw', raw, 'HKDF', false, ['deriveBits', 'deriveKey']);
  const parameters = (purpose: string) => ({
    name: 'HKDF', hash: 'SHA-256', salt: encoder.encode(context), info: encoder.encode(purpose),
  });
  const [key, proof] = await Promise.all([
    crypto.subtle.deriveKey(parameters('descriptor'), material, { name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt']),
    crypto.subtle.deriveBits(parameters('capability'), material, 256),
  ]);
  return { key, proof: Array.from(new Uint8Array(proof), (byte) => byte.toString(16).padStart(2, '0')).join('') };
}

export async function sealShare(item: ShareItem): Promise<{ sealed: SealedShare; proof: string }> {
  const { key, proof } = await credentials(item);
  const { title, type, size, mime } = item;
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const data = encoder.encode(JSON.stringify({ title, type, size, mime }));
  const ciphertext = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, data);
  return { sealed: { iv: toBase64(iv), ciphertext: toBase64(new Uint8Array(ciphertext)) }, proof };
}

export function shareURL(item: ShareIdentity): string {
  const url = new URL('./share.html', location.href);
  const secret = item.assetKey.replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
  url.hash = `${item.tier}.${item.id}.${secret}`;
  return url.href;
}

export async function openShare(hash: string, request: PublicRequest, readParts: ReadParts) {
  const match = hash.match(linkPattern);
  if (!match) throw new Error('Invalid share link.');
  const [, tier, id, secret] = match;
  const assetKey = `${secret.replaceAll('-', '+').replaceAll('_', '/')}=`;
  const identity = { tier: tier as Tier, id, assetKey };
  const { key, proof } = await credentials(identity);
  const path = `/share/${tier}/${id}`;
  const response = await request(path, proof);
  const { iv, ciphertext, expires } = await response.json() as SealedShare & { expires: number };
  if (!Number.isSafeInteger(expires) || (tier === 'never' ? expires !== 0 : expires <= Date.now())) {
    throw unavailable();
  }
  const data = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: fromBase64(iv) }, key, fromBase64(ciphertext));
  const { title, type, size, mime } = JSON.parse(decoder.decode(data)) as Pick<ShareItem, 'title' | 'type' | 'size' | 'mime'>;
  if (typeof title !== 'string' || (type !== 'text' && type !== 'file') || (mime !== undefined && typeof mime !== 'string')) {
    throw new Error('Invalid share link.');
  }
  const bytes = encryptedSize(size);
  let pending: Promise<Blob> | undefined;
  const load = () => {
    if (expires !== 0 && expires <= Date.now()) return Promise.reject(unavailable());
    pending ??= readParts(bytes, (index) => request(`${path}/${index}`, proof))
      .then((sealed) => openAttachment(sealed, { id, assetKey, size }))
      .catch((error: unknown) => {
        pending = undefined;
        throw error;
      });
    return pending;
  };
  return { title, type, mime: mime ?? '', size, expires, load };
}

export function unavailable(): Error {
  return new Error('This link expired or is no longer available.');
}
