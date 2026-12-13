import { ITEM_ID_PATTERN, MAX_PART, TIER_PATTERN, type Tier } from '../src/transfer.ts';

export const EXPIRY_KEY = new RegExp(`^${TIER_PATTERN}/${ITEM_ID_PATTERN}$`);
export const FIRST_PART = new RegExp(`^uploads/(${TIER_PATTERN}/${ITEM_ID_PATTERN})/0$`);
export const REVOCATION = 'revoked';
export const SHARE_RECORD = 'share.json';

export function storedExpiry(object: R2Object | null, tier: Tier): number | undefined {
  const value = object?.customMetadata?.expires;
  if (tier === 'never') return value === '0' ? 0 : undefined;
  const expires = Number(value);
  return Number.isSafeInteger(expires) && expires > 0 ? expires : undefined;
}

export async function deleteItemBytes(bucket: R2Bucket, prefix: string): Promise<void> {
  const keys = Array.from({ length: MAX_PART + 1 }, (_, i) => `${prefix}${i}`);
  await bucket.delete([...keys, prefix + SHARE_RECORD]);
}
