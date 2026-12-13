export type Tier = '1d' | '7d' | '30d' | 'never';
export interface ItemExpiry {
  tier: Tier;
  expires: number;
}
export const TIER_PATTERN = '(1d|7d|30d|never)';
export const ITEM_ID_PATTERN = '([a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})';

export const PART_BYTES = 16 * 1024 * 1024;
export const CHUNK_BYTES = 4 * 1024 * 1024;
export const TAG_BYTES = 16;
export const MAX_ATTACHMENT_BYTES = 256 * 1024 * 1024;
export const MAX_READ_ATTACHMENT_BYTES = 5_000_000_000; // Keep previously uploaded files readable and deletable.
export const LARGE_UPLOAD_BYTES = 100_000_000;
export const MAX_PREVIEW_BYTES = 64 * 1024 * 1024;
export const MAX_ENCRYPTED_ATTACHMENT_BYTES = MAX_ATTACHMENT_BYTES + Math.ceil(MAX_ATTACHMENT_BYTES / CHUNK_BYTES) * TAG_BYTES;
export const MAX_PART = Math.ceil((MAX_READ_ATTACHMENT_BYTES + Math.ceil(MAX_READ_ATTACHMENT_BYTES / CHUNK_BYTES) * TAG_BYTES) / PART_BYTES) - 1;
export const RETENTION_DAYS: Readonly<Record<Exclude<Tier, 'never'>, number>> = Object.freeze({
  '1d': 1,
  '7d': 7,
  '30d': 30,
});
