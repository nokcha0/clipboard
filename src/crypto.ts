const encoder = new TextEncoder();
const decoder = new TextDecoder('utf-8', { fatal: true });
const MAX_VAULT_BYTES = 3 * 1024 * 1024;
const VAULT_CONTEXT = 'web-clipboard/v1';

export class InvalidCredentials extends Error {
  name = 'InvalidCredentials';
}

export interface VaultPayload {
  version: 1;
  salt: string;
  iv: string;
  ciphertext: string;
}

export interface VaultRecord {
  revision: number;
  payload: VaultPayload;
}

export function toBase64(bytes: Uint8Array): string {
  let binary = '';
  for (let start = 0; start < bytes.length; start += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(start, start + 0x8000));
  }
  return btoa(binary);
}

export function fromBase64(base64: string): Uint8Array<ArrayBuffer> {
  const binary = atob(base64);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

function randomBytes(length: number): Uint8Array<ArrayBuffer> {
  return crypto.getRandomValues(new Uint8Array(new ArrayBuffer(length)));
}

export function createVaultSecret(): string {
  const bytes = randomBytes(32);
  return `clip1_${toBase64(bytes).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '')}`;
}

export async function importVaultSecret(value: string): Promise<CryptoKey> {
  const secret = value.trim();
  if (!/^clip1_[A-Za-z0-9_-]{43}$/.test(secret)) {
    throw new Error('The clipboard returned an invalid key.');
  }
  const bytes = fromBase64(secret.slice(6).replaceAll('-', '+').replaceAll('_', '/'));
  return crypto.subtle.importKey('raw', bytes, 'HKDF', false, ['deriveKey']);
}

export function createSalt(): string {
  return toBase64(randomBytes(32));
}

export async function deriveVaultKey(secret: CryptoKey, salt: string): Promise<CryptoKey> {
  const saltBytes = fromBase64(salt);
  if (saltBytes.length !== 32) throw new Error('The saved clipboard has an invalid salt.');
  return crypto.subtle.deriveKey(
    { name: 'HKDF', hash: 'SHA-256', salt: saltBytes, info: encoder.encode(`${VAULT_CONTEXT}/vault-key`) },
    secret,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  );
}

function encryptionParams(iv: Uint8Array<ArrayBuffer>, revision: number): AesGcmParams {
  return { name: 'AES-GCM', iv, additionalData: encoder.encode(`${VAULT_CONTEXT}/revision/${revision}`) };
}

export async function sealVault(
  items: unknown[], key: CryptoKey, salt: string, revision: number,
): Promise<VaultPayload> {
  const plaintext = encoder.encode(JSON.stringify({ items }));
  if (plaintext.length > MAX_VAULT_BYTES) {
    throw new Error('This vault is full (3 MiB). Delete an item and try again.');
  }
  const iv = randomBytes(12);
  const ciphertext = await crypto.subtle.encrypt(encryptionParams(iv, revision), key, plaintext);
  return { version: 1, salt, iv: toBase64(iv), ciphertext: toBase64(new Uint8Array(ciphertext)) };
}

export async function openVault(record: VaultRecord, key: CryptoKey): Promise<unknown[]> {
  const { payload, revision } = record;
  if (payload?.version !== 1) throw new Error('This vault uses an unsupported format.');
  const iv = fromBase64(payload.iv);
  const ciphertext = fromBase64(payload.ciphertext);
  if (iv.length !== 12 || ciphertext.length < 16 || ciphertext.length > MAX_VAULT_BYTES + 16) {
    throw new Error('The saved vault data is invalid.');
  }
  let plaintext: ArrayBuffer;
  try {
    plaintext = await crypto.subtle.decrypt(encryptionParams(iv, revision), key, ciphertext);
  } catch (error) {
    if (error instanceof Error && error.name === 'OperationError') {
      throw new InvalidCredentials('The saved clipboard could not be decrypted.');
    }
    throw error;
  }
  const parsed = JSON.parse(decoder.decode(plaintext)) as { items?: unknown };
  if (!Array.isArray(parsed.items)) throw new Error('The saved clipboard data is invalid.');
  return parsed.items;
}
